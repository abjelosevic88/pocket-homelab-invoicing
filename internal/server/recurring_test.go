package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/calendar"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
)

func TestNextRun(t *testing.T) {
	cases := []struct {
		from, freq string
		n          int
		want       string
	}{
		{"2026-01-31", "monthly", 1, "2026-02-28"},
		{"2026-01-15", "monthly", 1, "2026-02-15"},
		{"2026-01-15", "monthly", 3, "2026-04-15"},
		{"2026-11-30", "quarterly", 1, "2027-02-28"},
		{"2026-03-01", "weekly", 2, "2026-03-15"},
		{"2026-03-01", "biweekly", 1, "2026-03-15"},
		{"2024-02-29", "yearly", 1, "2025-03-01"},
		{"2026-12-31", "daily", 1, "2027-01-01"},
	}
	for _, c := range cases {
		if got := NextRun(c.from, c.freq, c.n); got != c.want {
			t.Errorf("NextRun(%s,%s,%d)=%s want %s", c.from, c.freq, c.n, got, c.want)
		}
	}
	ps, pe := periodFor("2026-02-01", "monthly", 1, "forward")
	if ps != "2026-02-01" || pe != "2026-02-28" {
		t.Errorf("period %s %s", ps, pe)
	}
	ps, pe = periodFor("2026-11-01", "monthly", 1, "arrears")
	if ps != "2026-10-01" || pe != "2026-10-31" {
		t.Errorf("arrears period %s %s", ps, pe)
	}
	ps, pe = periodFor("2026-01-01", "quarterly", 1, "arrears")
	if ps != "2025-10-01" || pe != "2025-12-31" {
		t.Errorf("arrears quarter %s %s", ps, pe)
	}
	if got := runDateFor(ps, pe, "arrears"); got != "2026-01-01" {
		t.Errorf("runDateFor = %s", got)
	}
}

func TestRecurringItemsWorkingDays(t *testing.T) {
	st := store.DefaultSettings()
	st.HoursPerDay = 8
	st.Holidays = []calendar.Holiday{{Date: "2026-05-01", Name: "Praznik rada", Yearly: true}}
	rec := &store.RecurringInvoice{QuantityMode: "working_days", Items: []store.RecurringItem{
		{Description: "Days – {month}", Unit: "day", Quantity: 21, UnitPrice: 400},
		{Description: "Hours", Unit: "hour", Quantity: 100, UnitPrice: 40},
		{Description: "Retainer", Unit: "month", Quantity: 1, UnitPrice: 1000},
	}}
	items, source := recurringItems(rec, st, "2026-05-01", "2026-05-31")
	if source != "working_days" {
		t.Fatalf("source %s", source)
	}
	// May 2026: 21 weekdays, 1 May (Friday) is a holiday -> 20
	if items[0].Quantity != 20 || items[1].Quantity != 160 || items[2].Quantity != 1 {
		t.Fatalf("quantities %v %v %v", items[0].Quantity, items[1].Quantity, items[2].Quantity)
	}
	if items[0].Description != "Days – May 2026" {
		t.Fatalf("placeholder: %q", items[0].Description)
	}
	rec.QuantityMode = "fixed"
	items, source = recurringItems(rec, st, "2026-05-01", "2026-05-31")
	if source != "profile" || items[0].Quantity != 21 {
		t.Fatalf("fixed mode: %s %v", source, items[0].Quantity)
	}
}

func TestShortNumber(t *testing.T) {
	for in, want := range map[string]string{"INV-005-2026": "005-2026", "005-2026": "005-2026", "R-2026-01": "2026-01", "2026-001": "2026-001", "INV": "INV"} {
		if got := shortNumber(in); got != want {
			t.Errorf("shortNumber(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConsumeOnceDiscount(t *testing.T) {
	rec := &store.RecurringInvoice{DiscountType: "fixed", DiscountValue: 20, DiscountOnce: true}
	if !consumeOnceDiscount(rec) || rec.DiscountType != "none" || rec.DiscountValue != 0 {
		t.Fatalf("once: %+v", rec)
	}
	if consumeOnceDiscount(rec) {
		t.Fatal("cleared twice")
	}
	rec = &store.RecurringInvoice{DiscountType: "fixed", DiscountValue: 20}
	if consumeOnceDiscount(rec) || rec.DiscountValue != 20 {
		t.Fatalf("every invoice: %+v", rec)
	}
}

func TestDraftAheadRecurring(t *testing.T) {
	cfg := testConfig(t.TempDir())
	st := openTestStore(t, cfg)
	s := New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ctx := context.Background()
	owner := &store.User{Email: "owner@example.com", Name: "Owner", Role: roleAdmin, PasswordHash: "x"}
	if err := st.CreateUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := s.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	c := &store.Client{Name: "Athena Studio", Currency: "EUR", BillingMode: "daily", DefaultRate: 400, PaymentTermsDays: 10}
	if err := st.CreateClient(ctx, owner.ID, c); err != nil {
		t.Fatal(err)
	}

	// 1. Arrears monthly profile whose next_run is 2027-01-01, checked on 2026-12-29:
	//    pre-creates one draft dated 2027-01-01 for December 2026 and advances next_run to 2027-02-01.
	rec := &store.RecurringInvoice{
		Name:         "Athena monthly",
		ClientID:     c.ID,
		Status:       "active",
		Frequency:    "monthly",
		Interval:     1,
		StartDate:    "2026-11-01",
		NextRun:      "2027-01-01",
		DueDays:      10,
		Currency:     "EUR",
		BillingMode:  "daily",
		QuantityMode: "working_days",
		PeriodMode:   "arrears",
		DraftAhead:   true,
		Items:        []store.RecurringItem{{Description: "Dev – {month}", Unit: "day", Quantity: 20, UnitPrice: 400}},
	}
	if err := st.SaveRecurring(ctx, owner.ID, rec); err != nil {
		t.Fatal(err)
	}

	inv, err := s.ensureDraftAhead(ctx, owner.ID, rec, "2026-12-29")
	if err != nil {
		t.Fatalf("ensureDraftAhead: %v", err)
	}
	if inv == nil {
		t.Fatal("expected pre-created draft, got nil")
	}
	if inv.Status != store.StatusDraft || inv.IssueDate != "2027-01-01" || inv.DueDate != "2027-01-11" {
		t.Fatalf("unexpected draft: status=%s issue=%s due=%s", inv.Status, inv.IssueDate, inv.DueDate)
	}
	if inv.PeriodStart == nil || *inv.PeriodStart != "2026-12-01" || inv.PeriodEnd == nil || *inv.PeriodEnd != "2026-12-31" {
		t.Fatalf("unexpected period: %v..%v", inv.PeriodStart, inv.PeriodEnd)
	}
	saved, err := st.GetRecurring(ctx, owner.ID, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.NextRun != "2027-02-01" || saved.Occurrences != 1 {
		t.Fatalf("expected next_run=2027-02-01 occurrences=1, got %s %d", saved.NextRun, saved.Occurrences)
	}

	// 2. Running again on 2026-12-29 or even on 2027-01-01 while draft #1 is still open must NOT create a second draft.
	if dup, err := s.ensureDraftAhead(ctx, owner.ID, saved, "2026-12-29"); err != nil || dup != nil {
		t.Fatalf("expected no duplicate on 2026-12-29: dup=%v err=%v", dup, err)
	}
	if dup, err := s.ensureDraftAhead(ctx, owner.ID, saved, "2027-01-01"); err != nil || dup != nil {
		t.Fatalf("expected no second draft while first is still open on 2027-01-01: dup=%v err=%v", dup, err)
	}

	// 3. Even if draft #1 is marked sent early on 2026-12-30, 2027-02-01 is outside the 1-month window
	//    (NextRun("2026-12-30","monthly",1) = "2027-01-30"), so Feb's draft waits until Jan 1.
	if _, err := st.CommitInvoice(ctx, owner.ID, inv.ID, nil, store.StatusSent, nil); err != nil {
		t.Fatal(err)
	}
	if early, err := s.ensureDraftAhead(ctx, owner.ID, saved, "2026-12-30"); err != nil || early != nil {
		t.Fatalf("expected no Feb draft on 2026-12-30: early=%v err=%v", early, err)
	}

	// 4. On 2027-01-01, once draft #1 is sent, draft #2 (dated 2027-02-01 for Jan 2027) is immediately eligible.
	inv2, err := s.ensureDraftAhead(ctx, owner.ID, saved, "2027-01-01")
	if err != nil {
		t.Fatalf("ensureDraftAhead Jan 1: %v", err)
	}
	if inv2 == nil || inv2.IssueDate != "2027-02-01" || inv2.Status != store.StatusDraft {
		t.Fatalf("expected Feb draft on Jan 1, got %+v", inv2)
	}
	if inv2.PeriodStart == nil || *inv2.PeriodStart != "2027-01-01" || inv2.PeriodEnd == nil || *inv2.PeriodEnd != "2027-01-31" {
		t.Fatalf("unexpected period2: %v..%v", inv2.PeriodStart, inv2.PeriodEnd)
	}

	// 5. Auto-send profiles never pre-create drafts, and profiles far in the future wait.
	autoRec := &store.RecurringInvoice{
		Name: "Auto", ClientID: c.ID, Status: "active", Frequency: "monthly", Interval: 1,
		StartDate: "2026-12-01", NextRun: "2027-01-01", Currency: "EUR", BillingMode: "monthly",
		AutoSend: true, DraftAhead: true,
		Items: []store.RecurringItem{{Description: "Retainer", Unit: "month", Quantity: 1, UnitPrice: 100}},
	}
	if err := st.SaveRecurring(ctx, owner.ID, autoRec); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ensureDraftAhead(ctx, owner.ID, autoRec, "2026-12-29"); err != nil || got != nil {
		t.Fatalf("auto_send should never draft ahead: got=%v err=%v", got, err)
	}

	farRec := &store.RecurringInvoice{
		Name: "Future", ClientID: c.ID, Status: "active", Frequency: "monthly", Interval: 1,
		StartDate: "2027-06-01", NextRun: "2027-06-01", Currency: "EUR", BillingMode: "monthly",
		DraftAhead: true,
		Items:      []store.RecurringItem{{Description: "Retainer", Unit: "month", Quantity: 1, UnitPrice: 100}},
	}
	if err := st.SaveRecurring(ctx, owner.ID, farRec); err != nil {
		t.Fatal(err)
	}
	if got, err := s.ensureDraftAhead(ctx, owner.ID, farRec, "2026-12-29"); err != nil || got != nil {
		t.Fatalf("far-future profile should not draft ahead yet: got=%v err=%v", got, err)
	}
}

func TestDraftAheadSchedulerAndStatusTrigger(t *testing.T) {
	cfg := testConfig(t.TempDir())
	st := openTestStore(t, cfg)
	s := New(cfg, st, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	ctx := context.Background()
	owner := &store.User{Email: "owner@example.com", Name: "Owner", Role: roleAdmin, PasswordHash: "x"}
	if err := st.CreateUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := s.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	call := apiCaller(t, s, st, owner.ID)
	code, cObj, raw := call("POST", "/clients", map[string]any{"name": "Acme", "currency": "EUR"})
	if code != 201 {
		t.Fatalf("client: %d %s", code, raw)
	}
	cid := int64(cObj["id"].(float64))

	// Create a weekly profile whose next_run is 2 days from today via API with draft_ahead: true.
	// Saving should immediately pre-create the draft for next_run!
	nextDate := time.Now().AddDate(0, 0, 2).Format("2006-01-02")
	code, recObj, raw := call("POST", "/recurring", map[string]any{
		"name":        "Weekly retainer",
		"client_id":   cid,
		"frequency":   "weekly",
		"interval":    1,
		"start_date":  nextDate,
		"next_run":    nextDate,
		"currency":    "EUR",
		"draft_ahead": true,
		"items":       []map[string]any{{"description": "Support", "unit": "unit", "quantity": 1, "unit_price": 500}},
	})
	if code != 200 {
		t.Fatalf("save recurring: %d %s", code, raw)
	}
	if recObj["next_run"] != NextRun(nextDate, "weekly", 1) {
		t.Fatalf("expected next_run to advance on save, got %v", recObj["next_run"])
	}

	// Scheduler run should be idempotent (0 generated because draft is already open).
	res := s.RunScheduler(ctx)
	if res["recurring_generated"] != 0 {
		t.Fatalf("expected 0 generated on scheduler rerun, got %v", res)
	}

	// Exactly 1 draft exists dated nextDate.
	invs, total, err := st.ListInvoices(ctx, owner.ID, store.InvoiceFilter{Status: store.StatusDraft})
	if err != nil || total != 1 || invs[0].IssueDate != nextDate {
		t.Fatalf("drafts: total=%d invs=%+v err=%v", total, invs, err)
	}

	// Auto-send + draft_ahead via API clears draft_ahead.
	code, autoObj, raw := call("POST", "/recurring", map[string]any{
		"name":        "Auto weekly",
		"client_id":   cid,
		"frequency":   "weekly",
		"interval":    1,
		"start_date":  nextDate,
		"next_run":    nextDate,
		"currency":    "EUR",
		"auto_send":   true,
		"draft_ahead": true,
		"items":       []map[string]any{{"description": "Auto", "unit": "unit", "quantity": 1, "unit_price": 100}},
	})
	if code != 200 {
		t.Fatalf("save auto recurring: %d %s", code, raw)
	}
	if autoObj["draft_ahead"] != false {
		t.Fatalf("expected draft_ahead=false when auto_send=true, got %v", autoObj["draft_ahead"])
	}

	// Marking a draft sent triggers maybeEnsureDraftAhead; here the second weekly run is today+9 (> today+7),
	// so it waits instead of creating two weeks ahead.
	code, _, raw = call("POST", fmt.Sprintf("/invoices/%d/status", invs[0].ID), map[string]any{"status": "sent"})
	if code != 200 {
		t.Fatalf("status sent: %d %s", code, raw)
	}
	_, draftsAfter, err := st.ListInvoices(ctx, owner.ID, store.InvoiceFilter{Status: store.StatusDraft})
	if err != nil || draftsAfter != 0 {
		t.Fatalf("expected 0 drafts after sending 2-days-early weekly draft, got %d (err=%v)", draftsAfter, err)
	}

	// Now test when the current draft is due today (so the following run is exactly 1 cycle ahead):
	// marking it sent immediately pre-creates the next cycle's draft.
	today := store.Today()
	recID := int64(recObj["id"].(float64))
	rec, err := st.GetRecurring(ctx, owner.ID, recID)
	if err != nil {
		t.Fatal(err)
	}
	rec.NextRun = today
	if err := st.SaveRecurring(ctx, owner.ID, rec); err != nil {
		t.Fatal(err)
	}
	res = s.RunScheduler(ctx)
	if res["recurring_generated"] != 1 {
		t.Fatalf("expected 1 due draft generated, got %v", res)
	}
	invs, total, err = st.ListInvoices(ctx, owner.ID, store.InvoiceFilter{Status: store.StatusDraft})
	if err != nil || total != 1 || invs[0].IssueDate != today {
		t.Fatalf("expected 1 draft dated today, got total=%d invs=%+v", total, invs)
	}
	code, _, raw = call("POST", fmt.Sprintf("/invoices/%d/status", invs[0].ID), map[string]any{"status": "sent"})
	if code != 200 {
		t.Fatalf("mark today's draft sent: %d %s", code, raw)
	}
	nextWeek := NextRun(today, "weekly", 1)
	invs, total, err = st.ListInvoices(ctx, owner.ID, store.InvoiceFilter{Status: store.StatusDraft})
	if err != nil || total != 1 || invs[0].IssueDate != nextWeek {
		t.Fatalf("expected next week's draft (%s) immediately after sending today's draft, got total=%d invs=%+v", nextWeek, total, invs)
	}
}
