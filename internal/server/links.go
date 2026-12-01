package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
)

// Pocket Core app links (docs/links.md in pocket-homelab-core): another
// Pocket app may act here for a person with a pcx_ token, only within these
// scopes. Every route not listed in linkRoutes stays closed to it, and it sees
// exactly the person's own invoices, payments and time.
//
// worklog:read|write is the worklog contract of Pocket Time
// (docs/worklog.md in pocket-homelab-time, see worklog.go): Pocket Time shows
// the time entries kept here, and writes time tracked there for a client here,
// ready to bill.
//
// invoices:write lets an app (Pocket CRM, when a deal is won) find or add a
// client and start an invoice — always as a draft (handleCreateInvoice); it
// can never send, change, pay or delete one.

var linkOffers = []core.Offer{
	{Scope: "invoices:read", Name: "See invoices and payments", Description: "List your invoices, their PDFs and the payments received — for your journal, and to send an invoice for signing."},
	{Scope: "invoices:write", Name: "Make draft invoices", Description: "Add a client and start an invoice as a draft for you to check and send — for example when a deal is won in Pocket CRM. It never sends anything."},
	{Scope: "worklog:read", Name: "See your time entries", Description: "See the time you logged for your clients here (when, how long, for which client and what it was) and your client names, for Pocket Time. Never rates or amounts."},
	{Scope: "worklog:write", Name: "Add time to bill", Description: "Add time you tracked elsewhere for a client as an unbilled time entry here, and change or remove only the entries it added itself. Time already on an invoice is never changed."},
}

// portable is what Pocket Move may copy out for a person (docs/move.md in
// pocket-homelab-core); Register adds move:export. There is no import yet:
// invoices carry their numbers and sent state, so they are not re-created
// from a file.
var portable = &core.Portable{
	Exports: []core.PortableExport{
		{Path: "/api/v1/export.json", File: "invoicing.json", Kind: core.KindPocket, Title: "Your clients, invoices with their lines, payments, recurring invoices, time, expenses, products, tax rates, templates and settings (no passwords)"},
	},
}

// capabilities is what Pocket Search, Pocket Day and Pocket Hub may read here
// (docs/capabilities.md in pocket-homelab-core; capabilities.go): one route
// each, reading only. Register adds the pocket:* offers. Nothing can be kept
// here from a quick line: an invoice needs a client, lines and a number.
var capabilities = core.Capabilities{
	Search: &core.Searchable{What: "Your invoices and quotes, by number, client, line or notes, and your clients by name",
		Kinds: []string{"invoice", "quote", "client"}, Bangs: []string{"invoice", "invoices", "quote"}},
	Day: &core.DayFeed{Label: "Invoicing", One: "invoice", Many: "invoices", Unit: "amount",
		What: "The invoices issued, payments received, invoices due and quotes sent or accepted that day (only payments count as money in)"},
	Widget: &core.Widget{Title: "Invoices", What: "Late invoices first, then those due soon, and this month's invoiced, received and outstanding totals"},
}

type linkRoute struct {
	methods string
	path    *regexp.Regexp
	scope   string // "" = any linked app
}

var linkRoutes = []linkRoute{
	{"GET", regexp.MustCompile(`^/api/v1/auth/me$`), ""},
	{"GET", regexp.MustCompile(`^/api/v1/invoices$`), "invoices:read"},
	{"GET", regexp.MustCompile(`^/api/v1/invoices/\d+$`), "invoices:read"},
	{"GET", regexp.MustCompile(`^/api/v1/invoices/\d+/pdf$`), "invoices:read"},
	{"GET", regexp.MustCompile(`^/api/v1/payments$`), "invoices:read"},
	{"GET", regexp.MustCompile(`^/api/v1/clients$`), "invoices:write"},
	{"POST", regexp.MustCompile(`^/api/v1/clients$`), "invoices:write"},
	{"POST", regexp.MustCompile(`^/api/v1/invoices$`), "invoices:write"},
	{"GET", regexp.MustCompile(`^/api/v1/worklog$`), "worklog:read"},
	{"GET", regexp.MustCompile(`^/api/v1/worklog/items$`), "worklog:read"},
	{"POST", regexp.MustCompile(`^/api/v1/worklog$`), "worklog:write"},
	{"DELETE", regexp.MustCompile(`^/api/v1/worklog/[^/]+$`), "worklog:write"},
}

var errLinkScope = errors.New("outside the link's scope")

func linkAllows(scopes []string, r *http.Request) bool {
	if portable.LinkAllows(scopes, r) || changeFeed.LinkAllows(scopes, r) || capabilities.LinkAllows(scopes, r) {
		return true
	}
	for _, lr := range linkRoutes {
		if !strings.Contains(" "+lr.methods+" ", " "+r.Method+" ") || !lr.path.MatchString(r.URL.Path) {
			continue
		}
		if lr.scope == "" {
			return true
		}
		for _, sc := range scopes {
			if sc == lr.scope {
				return true
			}
		}
	}
	return false
}

// linkUser validates a pcx_ token and maps it to the person it acts for. The
// second value is the acting app's slug.
func (s *Server) linkUser(ctx context.Context, tok string, r *http.Request) (*store.User, string, error) {
	in, err := s.core.Introspect(ctx, tok)
	if err != nil {
		return nil, "", err
	}
	if !in.Active || !in.Delegated() || in.Audience != "invoicing" || in.User == nil || in.User.Email == "" || in.App == nil || in.App.Slug == "" {
		return nil, "", http.ErrNoCookie
	}
	if !linkAllows(strings.Fields(in.Scope), r) {
		return nil, "", errLinkScope
	}
	u, err := s.coreIdentityUser(ctx, in)
	return u, in.App.Slug, err
}

type linkAppKey struct{}

// linkApp is the slug of the Pocket app acting through a Core link ("" = the person themselves).
func linkApp(ctx context.Context) string {
	a, _ := ctx.Value(linkAppKey{}).(string)
	return a
}
