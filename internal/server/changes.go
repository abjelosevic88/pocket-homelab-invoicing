package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
)

// The change feed (Pocket Core docs/changes.md): GET /api/v1/pocket/changes
// sends what changed in the person's export since a cursor, deletions
// included, for Pocket Insights and anything else that reads the export every
// night. It is part of the export: the same link scope (move:export), the
// same person, the same elements. The journal and its sources are
// store.Changes; this file is the reading side.

var changeFeed = store.Changes

// The export's lists of clients, invoices (each with its items, payments and
// attachments), payments and time entries. handleExportJSON writes them all
// (ids nil); the change feed loads the ones it names with the same code, so a
// record in the feed is exactly the element in the export.

func (s *Server) exportClients(ctx context.Context, uid int64, ids []int64) ([]store.Client, error) {
	if ids == nil {
		return s.store.ListClients(ctx, uid, true, "")
	}
	return s.store.ClientsByID(ctx, uid, ids)
}

func (s *Server) exportInvoices(ctx context.Context, uid int64, ids []int64) ([]store.Invoice, error) {
	list, _, err := s.store.ListInvoices(ctx, uid, store.InvoiceFilter{IDs: ids})
	if err != nil {
		return nil, err
	}
	full := make([]store.Invoice, 0, len(list))
	var first error
	for _, inv := range list {
		f, err := s.store.GetInvoice(ctx, uid, inv.ID)
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && first == nil { // gone in between is not an error
				first = err
			}
			continue
		}
		full = append(full, *f)
	}
	return full, first
}

func (s *Server) exportPayments(ctx context.Context, uid int64, ids []int64) ([]store.Payment, error) {
	return s.store.ListPayments(ctx, uid, store.PaymentFilter{IDs: ids})
}

func (s *Server) exportTimeEntries(ctx context.Context, uid int64, ids []int64) ([]store.TimeEntry, error) {
	return s.store.ListTimeEntries(ctx, uid, store.TimeFilter{IDs: ids})
}

// changeReader is the person's side of the feed.
func (s *Server) changeReader() core.ChangeReader {
	return core.ChangeReader{
		Owner: func(r *http.Request) (string, error) { return strconv.FormatInt(uidOf(r), 10), nil },
		Meta:  s.feedMeta,
		Load:  s.feedLoad,
		IDs:   s.feedIDs,
	}
}

// feedMeta is the export's top level that a reader needs: the version, the
// time and the base currency. No other setting (company details, e-mail
// texts, keys) leaves through the feed.
func (s *Server) feedMeta(r *http.Request) (map[string]any, error) {
	st, err := s.store.GetSettings(r.Context(), uidOf(r))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"version":     Version,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"settings":    map[string]any{"base_currency": st.BaseCurrency},
	}, nil
}

// feedLoad returns the records among ids that the person's export has, by id,
// each exactly as the export writes it. An id left out is a deletion.
func (s *Server) feedLoad(r *http.Request, kind string, ids []string) (map[string]any, error) {
	ctx, uid := r.Context(), uidOf(r)
	want := make([]int64, 0, len(ids))
	for _, id := range ids {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil && n > 0 {
			want = append(want, n)
		}
	}
	out := map[string]any{}
	if len(want) == 0 {
		return out, nil
	}
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	switch kind {
	case "client":
		list, err := s.exportClients(ctx, uid, want)
		for _, c := range list {
			out[key(c.ID)] = c
		}
		return out, err
	case "invoice":
		list, err := s.exportInvoices(ctx, uid, want)
		for _, inv := range list {
			out[key(inv.ID)] = inv
		}
		return out, err
	case "payment":
		list, err := s.exportPayments(ctx, uid, want)
		for _, p := range list {
			out[key(p.ID)] = p
		}
		return out, err
	case "time_entry":
		list, err := s.exportTimeEntries(ctx, uid, want)
		for _, t := range list {
			out[key(t.ID)] = t
		}
		return out, err
	}
	return nil, fmt.Errorf("unknown kind %q", kind)
}

// feedIDs lists every record of a kind the person's export has, in the
// export's order, from the same lists (an invoice's items, payments and
// attachments are loaded by feedLoad only).
func (s *Server) feedIDs(r *http.Request, kind string) ([]string, error) {
	ctx, uid := r.Context(), uidOf(r)
	var ids []string
	add := func(id int64) { ids = append(ids, strconv.FormatInt(id, 10)) }
	switch kind {
	case "client":
		list, err := s.exportClients(ctx, uid, nil)
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			add(c.ID)
		}
	case "invoice":
		list, _, err := s.store.ListInvoices(ctx, uid, store.InvoiceFilter{})
		if err != nil {
			return nil, err
		}
		for _, inv := range list {
			add(inv.ID)
		}
	case "payment":
		list, err := s.exportPayments(ctx, uid, nil)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			add(p.ID)
		}
	case "time_entry":
		list, err := s.exportTimeEntries(ctx, uid, nil)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			add(t.ID)
		}
	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	return ids, nil
}
