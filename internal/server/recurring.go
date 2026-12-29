package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/calendar"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
)

// NextRun computes the next run date after `from` for a frequency/interval.
func NextRun(from string, frequency string, interval int) string {
	t, err := time.Parse("2006-01-02", from)
	if err != nil {
		t = time.Now()
	}
	if interval < 1 {
		interval = 1
	}
	switch frequency {
	case "daily":
		t = t.AddDate(0, 0, interval)
	case "weekly":
		t = t.AddDate(0, 0, 7*interval)
	case "biweekly":
		t = t.AddDate(0, 0, 14*interval)
	case "quarterly":
		t = addMonthsClamped(t, 3*interval)
	case "yearly":
		t = t.AddDate(interval, 0, 0)
	default: // monthly
		t = addMonthsClamped(t, interval)
	}
	return t.Format("2006-01-02")
}

// addMonthsClamped adds months keeping the day-of-month when possible (Jan 31 + 1 month = Feb 28/29).
func addMonthsClamped(t time.Time, months int) time.Time {
	y, m, d := t.Date()
	first := time.Date(y, m+time.Month(months), 1, 0, 0, 0, 0, t.Location())
	last := first.AddDate(0, 1, -1).Day()
	if d > last {
		d = last
	}
	return time.Date(first.Year(), first.Month(), d, 0, 0, 0, 0, t.Location())
}

// periodFor returns the service period covered by a run on `runDate`.
// Forward profiles bill the period that starts on the run date; arrears
// profiles bill the period that ended the day before (run on Nov 1 -> October).
func periodFor(runDate, frequency string, interval int, periodMode string) (string, string) {
	t, err := time.Parse("2006-01-02", runDate)
	if err != nil {
		return "", ""
	}
	if periodMode == "arrears" {
		return shiftPeriod(t, frequency, -interval).Format("2006-01-02"), t.AddDate(0, 0, -1).Format("2006-01-02")
	}
	end, _ := time.Parse("2006-01-02", NextRun(runDate, frequency, interval))
	return t.Format("2006-01-02"), end.AddDate(0, 0, -1).Format("2006-01-02")
}

// shiftPeriod moves t by n periods of the given frequency (n may be negative).
func shiftPeriod(t time.Time, frequency string, n int) time.Time {
	switch frequency {
	case "daily":
		return t.AddDate(0, 0, n)
	case "weekly":
		return t.AddDate(0, 0, 7*n)
	case "biweekly":
		return t.AddDate(0, 0, 14*n)
	case "quarterly":
		return addMonthsClamped(t, 3*n)
	case "yearly":
		return t.AddDate(n, 0, 0)
	default:
		return addMonthsClamped(t, n)
	}
}

// runDateFor is the inverse of periodFor: the run date whose period starts on periodStart.
func runDateFor(periodStart, periodEnd, periodMode string) string {
	if periodMode == "arrears" {
		if t, err := time.Parse("2006-01-02", periodEnd); err == nil {
			return t.AddDate(0, 0, 1).Format("2006-01-02")
		}
	}
	return periodStart
}

// recurringItems expands a profile's line items for a service period: placeholders
// are filled and, for quantity_mode = working_days, day/hour quantities are derived
// from the working-days calendar. The second return value names the quantity source.
func recurringItems(rec *store.RecurringInvoice, st store.Settings, ps, pe string) ([]store.InvoiceItem, string) {
	t, err := time.Parse("2006-01-02", ps)
	if err != nil {
		t = time.Now()
	}
	source := "profile"
	var wd calendar.Result
	if rec.QuantityMode == "working_days" {
		if res, err := workingDays(st, ps, pe); err == nil {
			wd = res
			source = "working_days"
		}
	}
	items := make([]store.InvoiceItem, 0, len(rec.Items))
	for _, it := range rec.Items {
		desc := strings.ReplaceAll(it.Description, "{period}", fmt.Sprintf("%s – %s", ps, pe))
		desc = strings.ReplaceAll(desc, "{month}", t.Format("January 2006"))
		desc = strings.ReplaceAll(desc, "{year}", t.Format("2006"))
		qty := it.Quantity
		if source == "working_days" {
			switch it.Unit {
			case "day":
				qty = float64(wd.WorkingDays)
			case "hour":
				qty = float64(wd.WorkingDays) * st.HoursPerDay
			}
		}
		items = append(items, store.InvoiceItem{Description: desc, Unit: it.Unit, Quantity: qty, UnitPrice: it.UnitPrice, TaxRate: it.TaxRate, Discount: it.Discount})
	}
	return items, source
}

// consumeOnceDiscount clears a next-invoice-only discount after an invoice has used it.
func consumeOnceDiscount(rec *store.RecurringInvoice) bool {
	if !rec.DiscountOnce || rec.DiscountType == "none" || rec.DiscountType == "" {
		return false
	}
	rec.DiscountType, rec.DiscountValue = "none", 0
	return true
}

func (s *Server) handleListRecurring(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListRecurring(r.Context(), uidOf(r))
	if err != nil {
		s.fail(w, err, "list recurring")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetRecurring(w http.ResponseWriter, r *http.Request) {
	rec, err := s.store.GetRecurring(r.Context(), uidOf(r), idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "get recurring")
		return
	}
	invoices, _, _ := s.store.ListInvoices(r.Context(), uidOf(r), store.InvoiceFilter{Limit: 100})
	var generated []store.Invoice
	for _, inv := range invoices {
		if inv.RecurringID != nil && *inv.RecurringID == rec.ID {
			generated = append(generated, inv)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"recurring": rec, "invoices": generated})
}

func (s *Server) handleSaveRecurring(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := uidOf(r)
	var rec store.RecurringInvoice
	if id := idParam(r, "id"); id > 0 {
		existing, err := s.store.GetRecurring(ctx, uid, id)
		if err != nil {
			s.fail(w, err, "get recurring")
			return
		}
		rec = *existing
	}
	if err := decode(r, &rec); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	rec.ID = idParam(r, "id")
	client, err := s.store.GetClient(ctx, uid, rec.ClientID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "client not found")
		return
	}
	rec.TemplateID = s.ownTemplateID(ctx, uid, rec.TemplateID)
	st, _ := s.store.GetSettings(ctx, uid)
	if strings.TrimSpace(rec.Name) == "" {
		rec.Name = client.Name + " – " + firstNonEmpty(rec.Frequency, "monthly")
	}
	if rec.Frequency == "" {
		rec.Frequency = "monthly"
	}
	if rec.Interval < 1 {
		rec.Interval = 1
	}
	if rec.Status == "" {
		rec.Status = "active"
	}
	if rec.StartDate == "" {
		rec.StartDate = store.Today()
	}
	if rec.NextRun == "" || rec.NextRun < rec.StartDate {
		rec.NextRun = rec.StartDate
	}
	if rec.Currency == "" {
		rec.Currency = firstNonEmpty(client.Currency, st.BaseCurrency)
	}
	rec.Currency = strings.ToUpper(rec.Currency)
	if rec.BillingMode == "" {
		rec.BillingMode = "monthly"
	}
	if rec.DueDays <= 0 {
		rec.DueDays = firstNonZero(client.PaymentTermsDays, st.DefaultDueDays)
	}
	if rec.DiscountType == "" {
		rec.DiscountType = "none"
	}
	if rec.EndDate != nil && *rec.EndDate == "" {
		rec.EndDate = nil
	}
	if rec.QuantityMode != "working_days" {
		rec.QuantityMode = "fixed"
	}
	if rec.PeriodMode != "arrears" {
		rec.PeriodMode = "forward"
	}
	if rec.AutoSend {
		rec.DraftAhead = false
	}
	if len(rec.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "at least one line item is required")
		return
	}
	if err := s.store.SaveRecurring(ctx, uid, &rec); err != nil {
		s.fail(w, err, "save recurring")
		return
	}
	if _, err := s.ensureDraftAhead(ctx, uid, &rec, store.Today()); err != nil {
		s.log.Warn("recurring: draft ahead on save failed", "profile", rec.Name, "err", err)
	}
	saved, _ := s.store.GetRecurring(ctx, uid, rec.ID)
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteRecurring(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteRecurring(r.Context(), uidOf(r), idParam(r, "id")); err != nil {
		s.fail(w, err, "delete recurring")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRunRecurring(w http.ResponseWriter, r *http.Request) {
	rec, err := s.store.GetRecurring(r.Context(), uidOf(r), idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "get recurring")
		return
	}
	inv, err := s.runRecurring(r.Context(), uidOf(r), rec, store.Today(), true)
	if err != nil {
		s.fail(w, err, "run recurring")
		return
	}
	writeJSON(w, http.StatusCreated, inv)
}

// runRecurring generates one invoice for the profile dated runDate and advances the schedule.
func (s *Server) runRecurring(ctx context.Context, uid int64, rec *store.RecurringInvoice, runDate string, manual bool) (*store.Invoice, error) {
	st, err := s.store.GetSettings(ctx, uid)
	if err != nil {
		return nil, err
	}
	// A profile without its own due days follows the client's current payment terms.
	dueDays := rec.DueDays
	if dueDays <= 0 {
		if c, err := s.store.GetClient(ctx, uid, rec.ClientID); err == nil {
			dueDays = firstNonZero(c.PaymentTermsDays, st.DefaultDueDays)
		}
	}
	ps, pe := periodFor(runDate, rec.Frequency, rec.Interval, rec.PeriodMode)
	in := invoiceInput{
		ClientID: rec.ClientID, Currency: rec.Currency, BillingMode: rec.BillingMode, IssueDate: runDate,
		DiscountType: rec.DiscountType, DiscountValue: rec.DiscountValue, Footer: st.DefaultFooter, TemplateID: rec.TemplateID,
		PeriodStart: &ps, PeriodEnd: &pe,
		// An empty profile note/terms falls back to the defaults in Settings.
		Notes: firstNonEmpty(rec.Notes, st.DefaultNotes),
		Terms: firstNonEmpty(rec.Terms, strings.ReplaceAll(st.DefaultTerms, "{due_days}", fmt.Sprint(dueDays))),
	}
	// Fiscal counters continue from the client's previous invoice; only on drafts, since the
	// guess is checked before sending (an auto-sent invoice would carry it unseen).
	if !rec.AutoSend {
		_, in.CustomFields = s.suggestCustomFields(ctx, uid, rec.ClientID, st)
	}
	t, _ := time.Parse("2006-01-02", runDate)
	in.DueDate = t.AddDate(0, 0, dueDays).Format("2006-01-02")
	in.Items, _ = recurringItems(rec, st, ps, pe)
	inv := &store.Invoice{Status: store.StatusDraft}
	if err := s.applyInput(ctx, uid, inv, in, st); err != nil {
		return nil, err
	}
	inv.RecurringID = &rec.ID
	inv.Number, err = s.nextNumber(ctx, uid, &st, inv.IssueDate, inv.ClientName)
	if err != nil {
		return nil, err
	}
	if rec.AutoSend {
		s.transition(inv, store.StatusSent)
	}
	if err := s.store.CreateInvoice(ctx, uid, inv, s.invoiceEvent(ctx, uid, "created", inv)); err != nil {
		return nil, err
	}
	msg := "Generated by recurring profile " + rec.Name
	if !rec.AutoSend && runDate > store.Today() {
		msg += " (pre-created draft)"
	}
	s.store.LogActivity(ctx, uid, "invoice", inv.ID, "created", msg)
	// advance schedule
	if !manual || rec.NextRun <= runDate {
		rec.NextRun = NextRun(rec.NextRun, rec.Frequency, rec.Interval)
	}
	rec.LastRun = &runDate
	rec.Occurrences++
	consumeOnceDiscount(rec)
	if (rec.MaxOccurrences > 0 && rec.Occurrences >= rec.MaxOccurrences) || (rec.EndDate != nil && rec.NextRun > *rec.EndDate) {
		rec.Status = "completed"
	}
	if err := s.store.SaveRecurring(ctx, uid, rec); err != nil {
		return nil, err
	}
	full, _ := s.store.GetInvoice(ctx, uid, inv.ID)
	s.hooks.Emit(uid, "invoice.created", full)
	if rec.AutoSend {
		if err := s.sendInvoiceEmail(ctx, full, "", "", ""); err != nil {
			s.log.Warn("recurring: auto-send failed", "invoice", full.Number, "err", err)
		} else {
			s.hooks.Emit(uid, "invoice.sent", full)
		}
	}
	return full, nil
}

// ensureDraftAhead creates the next upcoming draft invoice for a profile with
// DraftAhead enabled (and AutoSend off) when next_run is in the future within
// one billing cycle of today and no draft already exists for this profile.
func (s *Server) ensureDraftAhead(ctx context.Context, uid int64, rec *store.RecurringInvoice, today string) (*store.Invoice, error) {
	if rec == nil || rec.Status != "active" || !rec.DraftAhead || rec.AutoSend {
		return nil, nil
	}
	if rec.NextRun == "" || rec.NextRun <= today {
		return nil, nil
	}
	if rec.EndDate != nil && rec.NextRun > *rec.EndDate {
		return nil, nil
	}
	if rec.MaxOccurrences > 0 && rec.Occurrences >= rec.MaxOccurrences {
		return nil, nil
	}
	if rec.NextRun > NextRun(today, rec.Frequency, rec.Interval) {
		return nil, nil
	}
	hasDraft, err := s.store.HasRecurringDraft(ctx, uid, rec.ID)
	if err != nil || hasDraft {
		return nil, err
	}
	return s.runRecurring(ctx, uid, rec, rec.NextRun, false)
}

// maybeEnsureDraftAhead tops up a recurring profile's pre-created draft when one of its
// invoices leaves draft status (sent, marked sent/paid, etc.).
func (s *Server) maybeEnsureDraftAhead(ctx context.Context, uid int64, recurringID *int64) {
	if recurringID == nil || *recurringID <= 0 {
		return
	}
	rec, err := s.store.GetRecurring(ctx, uid, *recurringID)
	if err != nil {
		return
	}
	if _, err := s.ensureDraftAhead(ctx, uid, rec, store.Today()); err != nil {
		s.log.Warn("recurring: draft ahead failed", "profile", rec.Name, "err", err)
	}
}

// RunScheduler executes all periodic jobs once. Safe to call concurrently with requests.
// Content jobs run per user, each with that user's own settings (SMTP, reminders, Pocket Documents)
// and touching only that user's records; exchange rates are box-wide.
func (s *Server) RunScheduler(ctx context.Context) map[string]any {
	result := map[string]any{}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		s.log.Error("scheduler: list users", "err", err)
	}
	generated, overdue, resolved, reminders := 0, 0, 0, 0
	for _, u := range users {
		g, o, p, rm := s.runSchedulerFor(ctx, u.ID)
		generated, overdue, resolved, reminders = generated+g, overdue+o, resolved+p, reminders+rm
	}
	result["recurring_generated"] = generated
	result["marked_overdue"] = overdue
	if resolved > 0 {
		result["documents_links_adopted"] = resolved
	}
	result["reminders_sent"] = reminders

	// Exchange rates (box-wide reference data)
	if s.rates.Name() != "none" {
		last, _ := s.store.GetKV(ctx, "rates_last_refresh")
		var lastT time.Time
		if last != "" {
			lastT, _ = time.Parse(time.RFC3339, last)
		}
		if time.Since(lastT) >= s.cfg.ExchangeRateRefresh {
			if n, err := s.refreshRates(ctx); err != nil {
				s.log.Warn("scheduler: rate refresh failed", "err", err)
			} else {
				result["rates_updated"] = n
				_ = s.store.SetKV(ctx, "rates_last_refresh", time.Now().UTC().Format(time.RFC3339))
			}
		}
	}
	_ = s.store.PurgeSessions(ctx)
	_ = s.store.SetKV(ctx, "scheduler_last_run", time.Now().UTC().Format(time.RFC3339))
	return result
}

// runSchedulerFor runs one user's recurring invoices, overdue marking, Pocket Documents
// follow-ups and payment reminders.
func (s *Server) runSchedulerFor(ctx context.Context, uid int64) (generated, overdue, resolved, reminders int) {
	// 1. Recurring invoices (catch up if several periods were missed while the container was down)
	due, err := s.store.DueRecurring(ctx, uid)
	if err != nil {
		s.log.Error("scheduler: list due recurring", "user", uid, "err", err)
	}
	for i := range due {
		rec := &due[i]
		for guard := 0; guard < 36 && rec.Status == "active" && rec.NextRun <= store.Today(); guard++ {
			if _, err := s.runRecurring(ctx, uid, rec, rec.NextRun, false); err != nil {
				s.log.Error("scheduler: recurring failed", "profile", rec.Name, "err", err)
				break
			}
			generated++
		}
	}

	// 1b. Pre-create the next cycle's draft for draft-ahead profiles
	ahead, err := s.store.DraftAheadRecurring(ctx, uid)
	if err != nil {
		s.log.Error("scheduler: list draft-ahead recurring", "user", uid, "err", err)
	}
	today := store.Today()
	for i := range ahead {
		inv, err := s.ensureDraftAhead(ctx, uid, &ahead[i], today)
		if err != nil {
			s.log.Error("scheduler: draft-ahead recurring failed", "profile", ahead[i].Name, "err", err)
			continue
		}
		if inv != nil {
			generated++
		}
	}

	// 2. Overdue marking
	ids, err := s.store.MarkOverdue(ctx, uid)
	if err != nil {
		s.log.Error("scheduler: mark overdue", "user", uid, "err", err)
	}
	for _, id := range ids {
		if inv, err := s.store.GetInvoice(ctx, uid, id); err == nil {
			s.store.LogActivity(ctx, uid, "invoice", id, "status", "Marked overdue")
			s.hooks.Emit(uid, "invoice.overdue", inv)
		}
	}
	overdue = len(ids)

	// 2a. Quotes past their valid-until date expire
	s.expireQuotes(ctx, uid)

	// 2b. Carry old Paperless links over to Pocket Documents (no-op once none are left)
	resolved = s.adoptPaperlessLinks(ctx, uid)

	// 3. Payment reminders with the user's own SMTP settings
	st, _ := s.store.GetSettings(ctx, uid)
	if st.RemindersEnabled && st.SMTPHost != "" {
		var days []int
		for _, d := range strings.Split(st.ReminderDays, ",") {
			var n int
			if _, err := fmt.Sscanf(strings.TrimSpace(d), "%d", &n); err == nil && n > 0 {
				days = append(days, n)
			}
		}
		list, _ := s.store.InvoicesDueForReminder(ctx, uid, days)
		for _, inv := range list {
			full, err := s.store.GetInvoice(ctx, uid, inv.ID)
			if err != nil {
				continue
			}
			subj := "Reminder: invoice {number} is overdue"
			body := "Hi {client},\n\nThis is a friendly reminder that invoice {number} for {balance} was due on {due_date}.\n\nView it online: {link}\n\nThanks,\n{company}"
			if err := s.sendInvoiceEmail(ctx, full, "", subj, body); err != nil {
				s.log.Warn("scheduler: reminder failed", "invoice", full.Number, "err", err)
				continue
			}
			s.store.LogActivity(ctx, uid, "invoice", full.ID, "reminder", "Payment reminder sent")
			reminders++
		}
	}
	return
}

func (s *Server) handleRunScheduler(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.RunScheduler(r.Context()))
}
