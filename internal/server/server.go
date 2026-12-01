// Package server wires the HTTP API, auth and the embedded SPA.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/config"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/currency"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/docx"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/pdf"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/pocketdocs"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/webhook"
)

// Version is injected at build time.
var Version = "dev"

// Server holds dependencies.
type Server struct {
	cfg      *config.Config
	store    *store.Store
	log      *slog.Logger
	pdf      pdf.Engine
	docx     docx.Converter
	rates    currency.Provider // default from config; Settings can override, see provider()
	provMu   sync.Mutex
	provName string
	prov     currency.Provider
	hooks    *webhook.Dispatcher
	pdMu     sync.Mutex
	pdNames  map[string]*pocketdocs.Names // Pocket Documents names per person and instance
	webFS    fs.FS
	started  time.Time
	requests atomic.Int64
	errors   atomic.Int64
	pdfCount atomic.Int64

	oidcMu sync.Mutex
	oidc   *oidcProvider // for the issuer in use; rebuilt when it changes

	core     *core.Client
	coreMu   sync.Mutex
	coreOK   bool
	coreErr  string
	modesMu  sync.Mutex // one connection-mode report to Core at a time
	resolved map[string]resolvedURL
}

type resolvedURL struct {
	url    string
	public string
	at     time.Time
}

// New creates a server.
func New(cfg *config.Config, st *store.Store, log *slog.Logger, webFS fs.FS) *Server {
	return &Server{
		cfg:      cfg,
		store:    st,
		log:      log,
		pdf:      pdf.NewEngine(cfg.PDFEngine, cfg.ChromiumPath, cfg.GotenbergURL),
		docx:     docx.NewConverter(cfg.DocxConverter, cfg.GotenbergURL, cfg.LibreOfficePath),
		rates:    currency.New(cfg.ExchangeRateProvider),
		hooks:    webhook.New(st, log),
		webFS:    webFS,
		started:  time.Now(),
		oidc:     &oidcProvider{},
		core:     core.New(cfg.CoreURL, core.Options{DB: st.DB, TokenFile: cfg.DataDir + "/core.token"}),
		resolved: map[string]resolvedURL{},
	}
}

// ---- Pocket Core ----

// coreLoop registers with Core on start (retrying until it answers) and
// re-registers every 30 minutes so version and last-seen stay fresh; each
// successful registration is followed by a report of everyone's Pocket
// Documents connection mode.
func (s *Server) coreLoop(ctx context.Context) {
	wait := 5 * time.Second
	for {
		err := s.registerWithCore(ctx)
		s.coreMu.Lock()
		s.coreOK, s.coreErr = err == nil, ""
		if err != nil {
			s.coreErr = err.Error()
		}
		s.coreMu.Unlock()
		if err != nil {
			s.log.Warn("pocket core: registration failed, retrying", "err", err, "in", wait.String())
		} else {
			wait = 30 * time.Minute
			s.reportModes(ctx, 0) // on start and every 30 minutes: how everyone reaches Pocket Documents
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err != nil && wait < 5*time.Minute {
			wait *= 2
		}
	}
}

func (s *Server) registerWithCore(ctx context.Context) error {
	m := core.Manifest{
		Slug: "invoicing", Name: "Pocket Invoicing",
		Description: "Self-hosted invoicing for freelancers, consultants and homelabbers.",
		Icon:        "/favicon.svg", Version: Version,
		URL: s.cfg.CoreAppURL, PublicURL: s.cfg.BaseURL, HealthPath: "/healthz", EnvPrefix: "INVOICING",
		Publishes:    []string{"invoicing.invoice_created", "invoicing.invoice_sent", "invoicing.invoice_paid"},
		Offers:       linkOffers,
		Portable:     portable,
		Uses:         linkUses(),
		Category:     "Work",
		Capabilities: capabilities,
	}
	if s.cfg.BaseURL != "" {
		// ask Core for a relying-party client so "Sign in with Pocket Core" needs no configuration
		m.OIDC = &core.OIDCRequest{RedirectURIs: []string{s.oidcCallbackURL()}}
	}
	reg, err := s.core.Register(ctx, s.cfg.CoreRegistrationKey, m)
	if err != nil {
		return err
	}
	if reg.Token != "" {
		s.log.Info("pocket core: registered, app token stored", "core", s.cfg.CoreURL)
	} else {
		s.log.Debug("pocket core: re-registered", "core", s.cfg.CoreURL)
	}
	return nil
}

// publish persists an event locally; the SDK retries network delivery.

// resolveSibling asks Core where a sibling app lives (cached a minute) so the
// *_URL settings may stay empty on a box with Core.
func (s *Server) resolveSibling(ctx context.Context, slug string) string {
	return s.resolveCached(ctx, slug).url
}

// resolveSiblingPublic is the address a browser opens for a sibling app.
func (s *Server) resolveSiblingPublic(ctx context.Context, slug string) string {
	r := s.resolveCached(ctx, slug)
	return firstNonEmpty(r.public, r.url)
}

func (s *Server) resolveCached(ctx context.Context, slug string) resolvedURL {
	if !s.core.Configured() {
		return resolvedURL{}
	}
	s.coreMu.Lock()
	if r, ok := s.resolved[slug]; ok && time.Since(r.at) < time.Minute {
		s.coreMu.Unlock()
		return r
	}
	s.coreMu.Unlock()
	r := resolvedURL{at: time.Now()}
	if res, err := s.core.Resolve(ctx, slug); err == nil {
		r.url, r.public = res.URL, res.PublicURL
	}
	s.coreMu.Lock()
	s.resolved[slug] = r
	s.coreMu.Unlock()
	return r
}

// coreStatus summarises the Pocket Core link for the About page.
func (s *Server) coreStatus() map[string]any {
	s.coreMu.Lock()
	defer s.coreMu.Unlock()
	return map[string]any{"configured": s.core.Configured(), "url": s.cfg.CoreURL, "registered": s.coreOK, "error": s.coreErr}
}

// provider returns the exchange rate provider chosen in Settings, falling back to the
// EXCHANGE_RATE_PROVIDER environment default.
func (s *Server) provider(ctx context.Context) currency.Provider {
	name := ""
	if st, err := s.store.GetGlobalSettings(ctx); err == nil {
		name = strings.ToLower(strings.TrimSpace(st.ExchangeRateProvider))
	}
	if name == "" {
		return s.rates
	}
	s.provMu.Lock()
	defer s.provMu.Unlock()
	if s.prov == nil || s.provName != name {
		s.prov, s.provName = currency.New(name), name
	}
	return s.prov
}

// Store exposes the store (used by the scheduler).
func (s *Server) Store() *store.Store { return s.store }

// Router builds the chi router.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	if s.cfg.TrustProxy {
		r.Use(middleware.RealIP)
	}
	r.Use(middleware.RequestID)
	r.Use(s.logging)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(middleware.Timeout(120 * time.Second))

	r.Get("/pocket-ask.js", s.core.AskWidget("invoicing"))
	r.Get("/healthz", s.handleHealth)
	r.Get("/readyz", s.handleReady)
	r.Get("/api/health", s.handleHealth)
	if s.cfg.MetricsEnabled {
		r.Get("/metrics", s.handleMetrics)
	}

	// Public (unauthenticated) invoice views
	r.Get("/i/{token}", s.handlePublicInvoice)
	r.Get("/i/{token}/pdf", s.handlePublicInvoicePDF)
	r.Get("/i/{token}/files/{aid}", s.handlePublicAttachment)
	// Public quote: the client reads it and accepts or declines it (quotes_public.go)
	r.Get("/q/{token}", s.handlePublicQuote)
	r.Get("/q/{token}/pdf", s.handlePublicQuotePDF)
	r.Post("/q/{token}/accept", s.handlePublicQuoteAccept)
	r.Post("/q/{token}/decline", s.handlePublicQuoteDecline)
	r.Get("/api/public/invoices/{token}", s.handlePublicInvoiceJSON)

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/login", s.handleLogin)
		r.Post("/auth/setup", s.handleSetup)
		r.Get("/auth/status", s.handleAuthStatus)
		r.Get("/auth/oidc/start", s.handleOIDCStart)
		r.Get("/auth/oidc/callback", s.handleOIDCCallback)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Post("/auth/logout", s.handleLogout)
			r.Get("/auth/me", s.handleMe)
			r.Put("/auth/me", s.handleUpdateMe)

			r.Get("/dashboard", s.handleDashboard)
			r.Get("/activity", s.handleActivity)

			r.Get("/settings", s.handleGetSettings)
			r.Put("/settings", s.handlePutSettings)
			r.Post("/settings/logo", s.handleUploadLogo)
			r.Delete("/settings/logo", s.handleDeleteLogo)
			r.Post("/settings/test-email", s.handleTestEmail)
			r.Post("/settings/test-documents", s.handleTestDocs)
			r.Post("/settings/test-time", s.handleTestTime)
			r.Post("/settings/test-sign", s.handleTestSign)

			// Currencies and exchange rates are box-wide reference data: everyone reads them,
			// only admins change them (see the admin group below).
			r.Get("/currencies", s.handleListCurrencies)
			r.Get("/rates", s.handleListRates)
			r.Get("/rates/convert", s.handleConvert)

			r.Get("/tax-rates", s.handleListTaxRates)
			r.Post("/tax-rates", s.handleSaveTaxRate)
			r.Put("/tax-rates/{id}", s.handleSaveTaxRate)
			r.Delete("/tax-rates/{id}", s.handleDeleteTaxRate)

			r.Get("/products", s.handleListProducts)
			r.Post("/products", s.handleSaveProduct)
			r.Put("/products/{id}", s.handleSaveProduct)
			r.Delete("/products/{id}", s.handleDeleteProduct)

			r.Get("/templates", s.handleListTemplates)
			r.Get("/templates/default-html", s.handleDefaultTemplateHTML)
			r.Get("/templates/placeholders", s.handlePlaceholders)
			r.Post("/templates/docx", s.handleUploadDocxTemplate)
			r.Post("/templates/{id}/docx", s.handleUploadDocxTemplate)
			r.Get("/templates/{id}/docx", s.handleDownloadDocxTemplate)
			r.Post("/templates", s.handleSaveTemplate)
			r.Put("/templates/{id}", s.handleSaveTemplate)
			r.Delete("/templates/{id}", s.handleDeleteTemplate)
			r.Get("/templates/{id}/preview", s.handlePreviewTemplate)
			r.Get("/templates/{id}/preview.pdf", s.handlePreviewTemplatePDF)

			r.Get("/clients", s.handleListClients)
			r.Post("/clients", s.handleCreateClient)
			r.Get("/clients/{id}", s.handleGetClient)
			r.Put("/clients/{id}", s.handleUpdateClient)
			r.Delete("/clients/{id}", s.handleDeleteClient)

			r.Get("/invoices", s.handleListInvoices)
			r.Post("/invoices", s.handleCreateInvoice)
			r.Get("/invoices/next-number", s.handleNextNumber)
			r.Get("/invoices/check-number", s.handleCheckNumber)
			r.Get("/invoices/next-custom-fields", s.handleNextCustomFields)
			r.Post("/invoices/from-time", s.handleInvoiceFromTime)
			r.Get("/invoices/{id}", s.handleGetInvoice)
			r.Put("/invoices/{id}", s.handleUpdateInvoice)
			r.Delete("/invoices/{id}", s.handleDeleteInvoice)
			r.Post("/invoices/{id}/status", s.handleInvoiceStatus)
			r.Post("/invoices/{id}/send", s.handleSendInvoice)
			r.Post("/invoices/{id}/duplicate", s.handleDuplicateInvoice)
			r.Get("/invoices/{id}/pdf", s.handleInvoicePDF)
			r.Post("/invoices/{id}/sign", s.handleInvoiceSign)
			r.Get("/invoices/{id}/html", s.handleInvoiceHTML)
			r.Get("/invoices/{id}/docx", s.handleInvoiceDocx)
			r.Get("/invoices/{id}/emails", s.handleInvoiceEmails)
			r.Get("/invoices/{id}/attachments", s.handleListAttachments)
			r.Post("/invoices/{id}/attachments", s.handleUploadAttachment)
			r.Get("/attachments/{aid}", s.handleDownloadAttachment)
			r.Delete("/attachments/{aid}", s.handleDeleteAttachment)
			r.Post("/attachments/{aid}/pocket-documents", s.handleAttachmentToDocs)
			r.Post("/invoices/{id}/pocket-documents", s.handleInvoiceToDocs)

			r.Get("/documents", s.handleListDocuments)
			r.Post("/documents", s.handleUploadDocuments)
			r.Get("/documents/categories", s.handleDocumentCategories)
			r.Get("/documents/{id}", s.handleGetDocument)
			r.Put("/documents/{id}", s.handleUpdateDocument)
			r.Delete("/documents/{id}", s.handleDeleteDocument)
			r.Get("/documents/{id}/file", s.handleDocumentFile)
			r.Post("/documents/{id}/file", s.handleReplaceDocumentFile)
			r.Post("/documents/{id}/pocket-documents", s.handleDocumentToDocs)

			r.Get("/pocket-documents/status", s.handleDocsStatus)
			r.Get("/pocket-sign/status", s.handleSignStatus)
			r.Get("/pocket-documents/documents", s.handleDocsSearch)
			r.Get("/pocket-documents/correspondents", s.handleDocsCorrespondents)
			r.Post("/pocket-documents/correspondents", s.handleCreateCorrespondent)
			r.Post("/pocket-documents/correspondents/sync", s.handleSyncCorrespondents)
			r.Get("/pocket-documents/documents/{pid}/file", s.handleDocsFile)
			r.Get("/pocket-documents/documents/{pid}/thumb", s.handleDocsFile)
			r.Post("/pocket-documents/documents/{pid}/import", s.handleDocsImport)
			r.Delete("/pocket-documents/links/{id}", s.handleUnlinkDocs)

			r.Get("/quotes", s.handleListQuotes)
			r.Post("/quotes", s.handleCreateQuote)
			r.Get("/quotes/next-number", s.handleNextQuoteNumber)
			r.Get("/quotes/{id}", s.handleGetQuote)
			r.Put("/quotes/{id}", s.handleUpdateQuote)
			r.Delete("/quotes/{id}", s.handleDeleteQuote)
			r.Post("/quotes/{id}/status", s.handleQuoteStatus)
			r.Post("/quotes/{id}/send", s.handleSendQuote)
			r.Post("/quotes/{id}/convert", s.handleConvertQuote)
			r.Post("/quotes/{id}/duplicate", s.handleDuplicateQuote)
			r.Get("/quotes/{id}/pdf", s.handleQuotePDF)

			r.Get("/payments", s.handleListPayments)
			r.Post("/payments", s.handleCreatePayment)
			r.Delete("/payments/{id}", s.handleDeletePayment)

			r.Get("/recurring", s.handleListRecurring)
			r.Post("/recurring", s.handleSaveRecurring)
			r.Get("/recurring/{id}", s.handleGetRecurring)
			r.Put("/recurring/{id}", s.handleSaveRecurring)
			r.Delete("/recurring/{id}", s.handleDeleteRecurring)
			r.Post("/recurring/{id}/run", s.handleRunRecurring)

			r.Get("/time", s.handleListTime)
			r.Post("/time", s.handleSaveTime)
			r.Get("/time/running", s.handleRunningTimer)
			r.Post("/time/start", s.handleStartTimer)
			r.Post("/time/stop", s.handleStopTimer)
			r.Put("/time/{id}", s.handleSaveTime)
			r.Delete("/time/{id}", s.handleDeleteTime)
			// Pocket Time's worklog contract (worklog.go)
			r.Get("/worklog", s.handleWorklog)
			r.Get("/worklog/items", s.handleWorklogItems)
			r.Post("/worklog", s.handleWorklogWrite)
			r.Delete("/worklog/{id}", s.handleWorklogDelete)

			r.Get("/expenses", s.handleListExpenses)
			r.Post("/expenses", s.handleSaveExpense)
			r.Put("/expenses/{id}", s.handleSaveExpense)
			r.Delete("/expenses/{id}", s.handleDeleteExpense)

			r.Get("/reports/revenue", s.handleReportRevenue)
			r.Get("/reports/clients", s.handleReportClients)
			r.Get("/reports/aging", s.handleReportAging)
			r.Get("/reports/tax", s.handleReportTax)
			r.Get("/reports/currencies", s.handleReportCurrencies)
			r.Get("/reports/time", s.handleReportTime)
			r.Get("/reports/income-tax", s.handleReportIncomeTax)
			r.Get("/reports/years", s.handleReportYears)
			r.Get("/reports/export.csv", s.handleExportCSV)
			r.Get("/reports/accountant-package.zip", s.handleAccountantPackage)

			r.Get("/calendar/working-days", s.handleWorkingDays)
			r.Get("/calendar/presets", s.handleHolidayPresets)
			r.Get("/month-end", s.handleMonthEndPlan)
			r.Post("/month-end", s.handleMonthEndCreate)

			r.Get("/tokens", s.handleListTokens)
			r.Post("/tokens", s.handleCreateToken)
			r.Delete("/tokens/{id}", s.handleDeleteToken)

			r.Get("/webhooks", s.handleListWebhooks)
			r.Post("/webhooks", s.handleSaveWebhook)
			r.Put("/webhooks/{id}", s.handleSaveWebhook)
			r.Delete("/webhooks/{id}", s.handleDeleteWebhook)
			r.Post("/webhooks/test", s.handleTestWebhook)

			// What Pocket Search, Day and Hub read (capabilities.go)
			r.Get("/pocket/search", core.SearchHandler(s.pocketSearch))
			r.Get("/pocket/day/{date}", core.DayHandler(s.pocketDay))
			r.Get("/pocket/widget", core.WidgetHandler(s.pocketWidget))

			r.Get("/export.json", s.handleExportJSON)
			r.Get(strings.TrimPrefix(core.ChangesPath, "/api/v1"), changeFeed.Handler(s.store.DB, s.changeReader()))
			r.Get(strings.TrimPrefix(core.PortablePath, "/api/v1"), portable.Handler())

			// Box-wide administration. Admins get no extra access to anyone's content here
			// except the whole-database backup, which is the box owner's disaster recovery.
			r.Group(func(r chi.Router) {
				r.Use(s.requireAdmin)
				r.Get("/settings/system", s.handleSystemInfo)
				r.Put("/currencies/{code}", s.handleUpdateCurrency)
				r.Put("/rates", s.handlePutRate)
				r.Delete("/rates/{quote}", s.handleDeleteRate)
				r.Post("/rates/refresh", s.handleRefreshRates)
				r.Get("/users", s.handleListUsers)
				r.Post("/users", s.handleCreateUser)
				r.Put("/users/{id}", s.handleUpdateUser)
				r.Delete("/users/{id}", s.handleDeleteUser)
				r.Get("/backup", s.handleBackup)
				r.Post("/scheduler/run", s.handleRunScheduler)
			})
		})
	})

	r.Get("/uploads/*", s.handleUploads)
	r.NotFound(s.handleSPA)
	return r
}

// ---------- helpers ----------

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		s.requests.Add(1)
		if ww.Status() >= 500 {
			s.errors.Add(1)
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			return
		}
		s.log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "dur", time.Since(start).String(), "ip", r.RemoteAddr)
	})
}

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, apiError{Error: msg})
}

func (s *Server) fail(w http.ResponseWriter, err error, context string) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	s.log.Error(context, "err", err)
	writeErr(w, http.StatusInternalServerError, context+": "+err.Error())
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	return dec.Decode(v)
}

func idParam(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return n
}

func qInt(r *http.Request, name string, def int) int {
	if v := r.URL.Query().Get(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func qInt64(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return n
}

func dateRange(r *http.Request) (string, string) {
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	now := time.Now()
	if from == "" {
		from = now.AddDate(-1, 0, 0).Format("2006-01-02")
	}
	if to == "" {
		to = now.AddDate(0, 0, 1).Format("2006-01-02")
	}
	return from, to
}

// ---------- health / metrics ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"core_outbox": s.coreOutboxHealth(r.Context()), "status": "ok", "version": Version, "uptime": time.Since(s.started).Round(time.Second).String()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DB.PingContext(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// Counts are box-wide; money figures are the box owner's own (never a sum across people).
	stats, _ := s.store.Dashboard(ctx, s.store.OwnerID(ctx))
	var invoices, clients, payments int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM invoices`).Scan(&invoices)
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM clients`).Scan(&clients)
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM payments`).Scan(&payments)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# HELP pocket_invoicing_info Build info.\n# TYPE pocket_invoicing_info gauge\npocket_invoicing_info{version=%q,pdf_engine=%q} 1\n", Version, s.pdf.Name())
	fmt.Fprintf(w, "# HELP pocket_invoicing_uptime_seconds Process uptime.\n# TYPE pocket_invoicing_uptime_seconds gauge\npocket_invoicing_uptime_seconds %d\n", int(time.Since(s.started).Seconds()))
	fmt.Fprintf(w, "# HELP pocket_invoicing_http_requests_total HTTP requests served.\n# TYPE pocket_invoicing_http_requests_total counter\npocket_invoicing_http_requests_total %d\n", s.requests.Load())
	fmt.Fprintf(w, "# HELP pocket_invoicing_http_errors_total HTTP 5xx responses.\n# TYPE pocket_invoicing_http_errors_total counter\npocket_invoicing_http_errors_total %d\n", s.errors.Load())
	fmt.Fprintf(w, "# HELP pocket_invoicing_pdf_renders_total PDFs rendered.\n# TYPE pocket_invoicing_pdf_renders_total counter\npocket_invoicing_pdf_renders_total %d\n", s.pdfCount.Load())
	fmt.Fprintf(w, "# HELP pocket_invoicing_invoices_total Invoices in database.\n# TYPE pocket_invoicing_invoices_total gauge\npocket_invoicing_invoices_total %d\n", invoices)
	fmt.Fprintf(w, "# HELP pocket_invoicing_clients_total Clients in database.\n# TYPE pocket_invoicing_clients_total gauge\npocket_invoicing_clients_total %d\n", clients)
	fmt.Fprintf(w, "# HELP pocket_invoicing_payments_total Payments in database.\n# TYPE pocket_invoicing_payments_total gauge\npocket_invoicing_payments_total %d\n", payments)
	fmt.Fprintf(w, "# HELP pocket_invoicing_outstanding_base Outstanding balance in base currency.\n# TYPE pocket_invoicing_outstanding_base gauge\npocket_invoicing_outstanding_base %.2f\n", stats.Outstanding)
	fmt.Fprintf(w, "# HELP pocket_invoicing_overdue_base Overdue balance in base currency.\n# TYPE pocket_invoicing_overdue_base gauge\npocket_invoicing_overdue_base %.2f\n", stats.Overdue)
	fmt.Fprintf(w, "# HELP pocket_invoicing_overdue_count Number of overdue invoices.\n# TYPE pocket_invoicing_overdue_count gauge\npocket_invoicing_overdue_count %d\n", stats.OverdueCount)
	fmt.Fprintf(w, "# HELP pocket_invoicing_unbilled_minutes Unbilled tracked minutes.\n# TYPE pocket_invoicing_unbilled_minutes gauge\npocket_invoicing_unbilled_minutes %d\n", stats.UnbilledMinutes)
}

// ---------- static / SPA ----------

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if s.webFS == nil {
		http.Error(w, "web UI not built (run `make web`)", http.StatusNotFound)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	if f, err := s.webFS.Open(path); err == nil {
		f.Close()
		if strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServerFS(s.webFS).ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	r.URL.Path = "/"
	http.FileServerFS(s.webFS).ServeHTTP(w, r)
}

func (s *Server) handleUploads(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(strings.TrimPrefix(r.URL.Path, "/uploads/"))
	p := filepath.Join(s.cfg.DataDir, "uploads", name)
	if _, err := os.Stat(p); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, p)
}

// readLogo returns the logo bytes and image type if set.
func (s *Server) readLogo(ctx context.Context, st store.Settings) ([]byte, string, string) {
	if st.LogoPath == "" {
		return nil, "", ""
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.DataDir, "uploads", filepath.Base(st.LogoPath)))
	if err != nil {
		return nil, "", ""
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(st.LogoPath), "."))
	mime := "image/png"
	typ := "PNG"
	switch ext {
	case "jpg", "jpeg":
		mime, typ = "image/jpeg", "JPG"
	case "gif":
		mime, typ = "image/gif", "GIF"
	case "svg":
		mime, typ = "image/svg+xml", ""
	}
	return b, typ, mime
}
