package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-invoicing/internal/store"
)

// feedEnv is a running app with an owner (API token ownerTok, Pocket Move
// link pcx_owner_export) and a household member (pcd_member-phone,
// pcx_member_export).
type feedEnv struct {
	t        *testing.T
	st       *store.Store
	ts       *httptest.Server
	ownerTok string
}

func newFeedEnv(t *testing.T) *feedEnv {
	t.Helper()
	fc := fakeCore(t)
	dir := t.TempDir()
	cfg := testConfig(dir)
	cfg.CoreURL = fc.URL
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := openTestStore(t, cfg)
	s := New(cfg, st, log, nil)
	ctx := context.Background()
	owner := &store.User{Email: "owner@example.com", Name: "Owner", Role: roleAdmin, PasswordHash: "x"}
	if err := st.CreateUser(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if err := s.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Router())
	t.Cleanup(ts.Close)
	tok, _, _ := st.CreateAPIToken(ctx, owner.ID, "owner")
	return &feedEnv{t: t, st: st, ts: ts, ownerTok: tok}
}

func (e *feedEnv) call(tok, method, path string, body any) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

// do calls and fails on anything but 2xx; it returns the "id" (or
// "payment.id") of the answer.
func (e *feedEnv) do(tok, method, path string, body any) int64 {
	e.t.Helper()
	code, out := e.call(tok, method, path, body)
	if code >= 300 {
		e.t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	var v struct {
		ID      int64 `json:"id"`
		Payment struct {
			ID int64 `json:"id"`
		} `json:"payment"`
	}
	_ = json.Unmarshal(out, &v)
	if v.ID == 0 {
		return v.Payment.ID
	}
	return v.ID
}

// export reads the person's export: the four lists by kind, each element by
// id in the export's order, and the top level.
type exportDoc struct {
	top   map[string]json.RawMessage
	order map[string][]string
	elems map[string]map[string]any
}

var feedKinds = map[string]string{"client": "clients", "invoice": "invoices", "payment": "payments", "time_entry": "time_entries"}

func (e *feedEnv) export(tok string) exportDoc {
	e.t.Helper()
	code, out := e.call(tok, "GET", "/api/v1/export.json", nil)
	if code != 200 {
		e.t.Fatalf("export: %d %s", code, out)
	}
	d := exportDoc{order: map[string][]string{}, elems: map[string]map[string]any{}}
	if err := json.Unmarshal(out, &d.top); err != nil {
		e.t.Fatal(err)
	}
	for kind, list := range feedKinds {
		var elems []map[string]any
		if err := json.Unmarshal(d.top[list], &elems); err != nil {
			e.t.Fatalf("export %s: %v", list, err)
		}
		d.elems[kind] = map[string]any{}
		for _, el := range elems {
			id := strconv.FormatInt(int64(el["id"].(float64)), 10)
			d.order[kind] = append(d.order[kind], id)
			d.elems[kind][id] = el
		}
	}
	return d
}

type feedAnswer struct {
	Format  string         `json:"format"`
	Cursor  string         `json:"cursor"`
	Reset   bool           `json:"reset"`
	Full    bool           `json:"full"`
	More    bool           `json:"more"`
	Meta    map[string]any `json:"meta"`
	Changes []struct {
		Kind   string `json:"kind"`
		ID     string `json:"id"`
		Op     string `json:"op"`
		Record any    `json:"record"`
	} `json:"changes"`
}

func (e *feedEnv) feed(tok, query string) feedAnswer {
	e.t.Helper()
	code, out := e.call(tok, "GET", core.ChangesPath+"?"+query, nil)
	if code != 200 {
		e.t.Fatalf("changes?%s: %d %s", query, code, out)
	}
	var a feedAnswer
	if err := json.Unmarshal(out, &a); err != nil {
		e.t.Fatalf("changes: %v %s", err, out)
	}
	if a.Format != core.ChangesFormat || a.More {
		e.t.Fatalf("changes: %s", out)
	}
	return a
}

// seed fills the person's business: three clients, two invoices with items
// (one sent and part paid, one draft), an attachment, time entries (one
// billed on an invoice). It returns the ids by name.
func (e *feedEnv) seed(tok, email, prefix string) map[string]int64 {
	e.t.Helper()
	ids := map[string]int64{}
	ids["c1"] = e.do(tok, "POST", "/api/v1/clients", map[string]any{"name": prefix + " Acme d.o.o.", "currency": "EUR", "email": "ana@acme.example", "default_rate": 60})
	ids["c2"] = e.do(tok, "POST", "/api/v1/clients", map[string]any{"name": prefix + " Wisestack", "currency": "USD", "tax_id": "4200000000001"})
	ids["c3"] = e.do(tok, "POST", "/api/v1/clients", map[string]any{"name": prefix + " Short job", "currency": "EUR"})
	ids["i1"] = e.do(tok, "POST", "/api/v1/invoices", map[string]any{"client_id": ids["c1"], "status": "sent", "issue_date": "2026-11-02", "due_date": "2099-12-01",
		"currency": "EUR", "items": []map[string]any{
			{"description": "Backend work", "unit": "h", "quantity": 12.5, "unit_price": 60, "tax_rate": 17},
			{"description": "Hosting", "unit": "mo", "quantity": 1, "unit_price": 25.5},
		}})
	ids["i2"] = e.do(tok, "POST", "/api/v1/invoices", map[string]any{"client_id": ids["c2"], "issue_date": "2026-11-20", "due_date": "2099-12-20",
		"currency": "USD", "exchange_rate": 0.92, "discount_type": "percent", "discount_value": 10, "items": []map[string]any{
			{"description": "Consulting", "unit": "d", "quantity": 3, "unit_price": 800},
		}})
	ids["p1"] = e.do(tok, "POST", "/api/v1/payments", map[string]any{"invoice_id": ids["i1"], "date": "2026-11-10", "amount": 300, "reference": "SEPA 1"})
	ids["t1"] = e.do(tok, "POST", "/api/v1/time", map[string]any{"client_id": ids["c1"], "project": "API", "description": "Endpoints", "started_at": "2026-11-03T08:00:00Z", "duration_minutes": 150})
	ids["t2"] = e.do(tok, "POST", "/api/v1/time", map[string]any{"client_id": ids["c2"], "description": "Workshop", "started_at": "2026-11-04T09:00:00Z", "duration_minutes": 240, "rate": 95, "invoice_id": ids["i2"]})
	ids["t3"] = e.do(tok, "POST", "/api/v1/time", map[string]any{"client_id": ids["c3"], "description": "Call", "started_at": "2026-11-05T10:00:00Z", "duration_minutes": 30, "billable": false})
	u, err := e.st.GetUserByEmail(context.Background(), email)
	if err != nil {
		e.t.Fatal(err)
	}
	a := &store.Attachment{InvoiceID: ids["i1"], Filename: "timesheet.pdf", StoredName: "x.pdf", ContentType: "application/pdf", Size: 1234}
	if err := e.st.CreateAttachment(context.Background(), u.ID, a); err != nil {
		e.t.Fatal(err)
	}
	return ids
}

// checkFull: the full listing is the export, element by element and in its
// order, and the meta are the export's version and base currency only.
func checkFull(t *testing.T, a feedAnswer, d exportDoc) {
	t.Helper()
	if !a.Full || a.Reset || a.Cursor == "" {
		t.Fatalf("full listing: full=%v reset=%v cursor=%q", a.Full, a.Reset, a.Cursor)
	}
	got := map[string][]string{}
	for _, c := range a.Changes {
		if c.Op != "upsert" {
			t.Fatalf("full listing with a %s: %+v", c.Op, c)
		}
		got[c.Kind] = append(got[c.Kind], c.ID)
		want, ok := d.elems[c.Kind][c.ID]
		if !ok {
			t.Fatalf("%s %s is in the feed but not in the export", c.Kind, c.ID)
		}
		if !reflect.DeepEqual(c.Record, want) {
			gj, _ := json.Marshal(c.Record)
			wj, _ := json.Marshal(want)
			t.Fatalf("%s %s differs from the export:\nfeed   %s\nexport %s", c.Kind, c.ID, gj, wj)
		}
	}
	for kind := range feedKinds {
		if !reflect.DeepEqual(got[kind], d.order[kind]) {
			t.Fatalf("%s: feed lists %v, export has %v", kind, got[kind], d.order[kind])
		}
	}
	var version string
	var settings map[string]any
	_ = json.Unmarshal(d.top["version"], &version)
	_ = json.Unmarshal(d.top["settings"], &settings)
	if len(a.Meta) != 3 || a.Meta["version"] != version || a.Meta["exported_at"] == "" {
		t.Fatalf("meta: %v", a.Meta)
	}
	if _, ok := d.top["schema_version"]; ok {
		t.Fatal("the export has a schema_version now: send it in the meta too")
	}
	if ms, _ := a.Meta["settings"].(map[string]any); len(ms) != 1 || ms["base_currency"] != settings["base_currency"] || ms["base_currency"] == "" {
		t.Fatalf("meta settings: %v (export %v)", a.Meta["settings"], settings["base_currency"])
	}
}

func TestChangeFeedFullIsTheExport(t *testing.T) {
	e := newFeedEnv(t)
	owner := e.seed(e.ownerTok, "owner@example.com", "Owner")
	// the member's own business never shows up in the owner's feed
	e.seed("pcd_member-phone", "member@example.com", "Member")
	if code, out := e.call(e.ownerTok, "PUT", fmt.Sprintf("/api/v1/clients/%d", owner["c3"]), map[string]any{"name": "Owner Short job", "currency": "EUR", "archived": true}); code != 200 {
		t.Fatalf("archive: %d %s", code, out)
	}

	d := e.export("pcx_owner_export")
	for kind, n := range map[string]int{"client": 3, "invoice": 2, "payment": 1, "time_entry": 3} {
		if len(d.order[kind]) != n {
			t.Fatalf("owner's export has %d %s, want %d", len(d.order[kind]), kind, n)
		}
	}
	inv := d.elems["invoice"][strconv.FormatInt(owner["i1"], 10)].(map[string]any)
	if len(inv["items"].([]any)) != 2 || len(inv["payments"].([]any)) != 1 || len(inv["attachments"].([]any)) != 1 || inv["amount_paid"].(float64) != 300 {
		t.Fatalf("seeded invoice: %v", inv)
	}
	checkFull(t, e.feed("pcx_owner_export", "full=1"), d)
	// the session (an API token) reads the same feed as the link
	checkFull(t, e.feed(e.ownerTok, "full=1"), d)
	// and the member's link reads the member's
	checkFull(t, e.feed("pcx_member_export", "full=1"), e.export("pcx_member_export"))
}

func TestChangeFeedIncremental(t *testing.T) {
	e := newFeedEnv(t)
	ids := e.seed(e.ownerTok, "owner@example.com", "Owner")
	e.seed("pcd_member-phone", "member@example.com", "Member")
	tok := "pcx_owner_export"
	id := func(name string) string { return strconv.FormatInt(ids[name], 10) }

	// No cursor: a reset with the head cursor.
	a := e.feed(tok, "")
	if !a.Reset || a.Cursor == "" || len(a.Changes) != 0 {
		t.Fatalf("no cursor: %+v", a)
	}
	cursor := e.feed(tok, "full=1").Cursor
	memberCursor := e.feed("pcx_member_export", "full=1").Cursor

	// step makes a change, reads the feed since the last cursor and checks
	// it: every upsert is the export's element now, every delete is gone from
	// the export, and the ops by kind:id are want (exact) or include want.
	step := func(name string, exact bool, wantFn func() map[string]string, change func()) feedAnswer {
		t.Helper()
		change()
		want := wantFn()
		a := e.feed(tok, "since="+cursor)
		if a.Reset || a.Full {
			t.Fatalf("%s: reset=%v full=%v", name, a.Reset, a.Full)
		}
		d := e.export(tok)
		got := map[string]string{}
		for _, c := range a.Changes {
			k := c.Kind + ":" + c.ID
			if _, dup := got[k]; dup {
				t.Fatalf("%s: %s listed twice", name, k)
			}
			got[k] = c.Op
			el, inExport := d.elems[c.Kind][c.ID]
			switch c.Op {
			case "upsert":
				if !reflect.DeepEqual(c.Record, el) {
					gj, _ := json.Marshal(c.Record)
					wj, _ := json.Marshal(el)
					t.Fatalf("%s: %s differs from the export:\nfeed   %s\nexport %s", name, k, gj, wj)
				}
			case "delete":
				if inExport || c.Record != nil {
					t.Fatalf("%s: %s deleted but still in the export", name, k)
				}
			default:
				t.Fatalf("%s: op %q", name, c.Op)
			}
		}
		for k, op := range want {
			if got[k] != op {
				t.Fatalf("%s: %s is %q, want %q (got %v)", name, k, got[k], op, got)
			}
		}
		if exact && len(got) != len(want) {
			t.Fatalf("%s: got %v, want exactly %v", name, got, want)
		}
		if a.Cursor == cursor {
			t.Fatalf("%s: the cursor did not move", name)
		}
		cursor = a.Cursor
		// nothing new since
		if again := e.feed(tok, "since="+cursor); len(again.Changes) != 0 || again.Reset {
			t.Fatalf("%s: changes again: %+v", name, again)
		}
		return a
	}
	record := func(a feedAnswer, kind, id string) map[string]any {
		for _, c := range a.Changes {
			if c.Kind == kind && c.ID == id && c.Op == "upsert" {
				return c.Record.(map[string]any)
			}
		}
		t.Fatalf("%s %s not in %+v", kind, id, a.Changes)
		return nil
	}

	ops := func(kv ...string) func() map[string]string {
		return func() map[string]string {
			m := map[string]string{}
			for i := 0; i+2 < len(kv); i += 3 {
				m[kv[i]+":"+id(kv[i+1])] = kv[i+2]
			}
			return m
		}
	}

	// update
	step("time entry updated", true, ops("time_entry", "t1", "upsert"), func() {
		e.do(e.ownerTok, "PUT", "/api/v1/time/"+id("t1"), map[string]any{"description": "Endpoints and tests", "duration_minutes": 180})
	})
	// insert
	step("time entry added", true, ops("time_entry", "t4", "upsert"), func() {
		ids["t4"] = e.do(e.ownerTok, "POST", "/api/v1/time", map[string]any{"client_id": ids["c1"], "description": "Review", "started_at": "2026-11-06T08:00:00Z", "duration_minutes": 45})
	})
	// delete
	step("time entry deleted", true, ops("time_entry", "t3", "delete"), func() {
		e.do(e.ownerTok, "DELETE", "/api/v1/time/"+id("t3"), nil)
	})

	// an item added to an invoice: the invoice (and its client's totals)
	a = step("item added", false, ops("invoice", "i1", "upsert", "client", "c1", "upsert"), func() {
		code, out := e.call(e.ownerTok, "GET", "/api/v1/invoices/"+id("i1"), nil)
		var inv map[string]any
		if code != 200 || json.Unmarshal(out, &inv) != nil {
			t.Fatalf("get invoice: %d %s", code, out)
		}
		inv["items"] = append(inv["items"].([]any), map[string]any{"description": "Support", "unit": "h", "quantity": 2, "unit_price": 60})
		e.do(e.ownerTok, "PUT", "/api/v1/invoices/"+id("i1"), inv)
	})
	if items := record(a, "invoice", id("i1"))["items"].([]any); len(items) != 3 {
		t.Fatalf("invoice items after adding one: %v", items)
	}
	for _, c := range a.Changes {
		if c.Kind == "time_entry" || c.Kind == "invoice" && c.ID != id("i1") {
			t.Fatalf("item added: unrelated %s %s", c.Kind, c.ID)
		}
	}

	// a line or an attachment changed on its own (no write to the invoice row): still the invoice
	step("line changed alone", true, ops("invoice", "i1", "upsert"), func() {
		if _, err := e.st.DB.Exec(`UPDATE invoice_items SET description = 'Backend work (API)' WHERE invoice_id = ? AND description = 'Backend work'`, ids["i1"]); err != nil {
			t.Fatal(err)
		}
	})
	a = step("attachment added", true, ops("invoice", "i1", "upsert"), func() {
		u, _ := e.st.GetUserByEmail(context.Background(), "owner@example.com")
		if err := e.st.CreateAttachment(context.Background(), u.ID, &store.Attachment{InvoiceID: ids["i1"], Filename: "receipt.png", StoredName: "y.png", ContentType: "image/png", Size: 99}); err != nil {
			t.Fatal(err)
		}
	})
	if n := len(record(a, "invoice", id("i1"))["attachments"].([]any)); n != 2 {
		t.Fatalf("attachments: %d", n)
	}

	// an invoice renumbered: its payments carry the number
	a = step("invoice renumbered", false, ops("invoice", "i1", "upsert", "payment", "p1", "upsert"), func() {
		code, out := e.call(e.ownerTok, "GET", "/api/v1/invoices/"+id("i1"), nil)
		var inv map[string]any
		if code != 200 || json.Unmarshal(out, &inv) != nil {
			t.Fatalf("get invoice: %d %s", code, out)
		}
		inv["number"] = "ACME-2026-001"
		e.do(e.ownerTok, "PUT", "/api/v1/invoices/"+id("i1"), inv)
	})
	if n := record(a, "payment", id("p1"))["invoice_number"]; n != "ACME-2026-001" {
		t.Fatalf("payment's invoice_number: %v", n)
	}

	// a payment changed on its own: the payment and the invoice it is listed in
	step("payment changed alone", true, ops("payment", "p1", "upsert", "invoice", "i1", "upsert"), func() {
		if _, err := e.st.DB.Exec(`UPDATE payments SET reference = 'SEPA 1 (corrected)' WHERE id = ?`, ids["p1"]); err != nil {
			t.Fatal(err)
		}
	})

	// a payment recorded: the payment, the invoice's amount_paid, the client's outstanding
	before := e.export(tok).elems["invoice"][id("i2")].(map[string]any)
	e.do(e.ownerTok, "POST", "/api/v1/invoices/"+id("i2")+"/status", map[string]any{"status": "sent"})
	cursor = e.feed(tok, "since="+cursor).Cursor
	a = step("payment recorded", true, ops("payment", "p2", "upsert", "invoice", "i2", "upsert", "client", "c2", "upsert"), func() {
		ids["p2"] = e.do(e.ownerTok, "POST", "/api/v1/payments", map[string]any{"invoice_id": ids["i2"], "date": "2026-11-25", "amount": 500, "currency": "USD"})
	})
	if record(a, "payment", id("p2"))["applied_amount"].(float64) != 500 {
		t.Fatalf("payment: %v", record(a, "payment", id("p2")))
	}
	if paid := record(a, "invoice", id("i2"))["amount_paid"].(float64); paid != 500 || before["amount_paid"].(float64) != 0 {
		t.Fatalf("amount_paid %v → %v", before["amount_paid"], paid)
	}
	if record(a, "client", id("c2"))["outstanding"].(float64) <= 0 {
		t.Fatalf("client outstanding: %v", record(a, "client", id("c2")))
	}

	// a client renamed: the client, its invoices, their payments and its time entries
	a = step("client renamed", true, ops("client", "c1", "upsert", "invoice", "i1", "upsert", "payment", "p1", "upsert",
		"time_entry", "t1", "upsert", "time_entry", "t4", "upsert"), func() {
		e.do(e.ownerTok, "PUT", "/api/v1/clients/"+id("c1"), map[string]any{"name": "Acme Renamed d.o.o.", "currency": "EUR"})
	})
	for _, k := range [][2]string{{"invoice", id("i1")}, {"payment", id("p1")}, {"time_entry", id("t1")}, {"time_entry", id("t4")}} {
		if n := record(a, k[0], k[1])["client_name"]; n != "Acme Renamed d.o.o." {
			t.Fatalf("%s %s client_name %v", k[0], k[1], n)
		}
	}
	for _, c := range a.Changes {
		if c.ID == id("i2") || c.ID == id("c2") || c.ID == id("p2") {
			t.Fatalf("client renamed: unrelated %s %s", c.Kind, c.ID)
		}
	}

	// an invoice deleted: it and its payment go, its time is unbilled again,
	// its client's totals change
	step("invoice deleted", true, ops("invoice", "i2", "delete", "payment", "p2", "delete",
		"time_entry", "t2", "upsert", "client", "c2", "upsert"), func() {
		e.do(e.ownerTok, "DELETE", "/api/v1/invoices/"+id("i2"), nil)
	})

	// a client deleted (no invoices left): it and its time entries go
	step("client deleted", true, ops("client", "c2", "delete", "time_entry", "t2", "delete"), func() {
		code, out := e.call(e.ownerTok, "DELETE", "/api/v1/clients/"+id("c2"), nil)
		if code != 200 || !bytes.Contains(out, []byte(`"deleted":true`)) {
			t.Fatalf("delete client: %d %s", code, out)
		}
	})

	// After all that, the full listing is still the export.
	checkFull(t, e.feed(tok, "full=1"), e.export(tok))
	// None of it reached the member.
	if m := e.feed("pcx_member_export", "since="+memberCursor); m.Reset || len(m.Changes) != 0 {
		t.Fatalf("the member's feed saw the owner's changes: %+v", m)
	}
	// A cursor from nowhere is a reset.
	if r := e.feed(tok, "since=v1.nope.3.4"); !r.Reset || len(r.Changes) != 0 {
		t.Fatalf("foreign cursor: %+v", r)
	}
}

// The feed is part of the export: a move:export link reaches it (GET only),
// no other link scope does.
func TestChangeFeedLinkScope(t *testing.T) {
	e := newFeedEnv(t)
	e.seed("pcd_member-phone", "member@example.com", "Member")
	for _, c := range []struct {
		tok, method string
		want        int
	}{
		{"pcx_member_export", "GET", 200},
		{"pcx_owner_export", "GET", 200},
		{"pcx_member_import", "GET", 403},
		{"pcx_member_read", "GET", 403},
		{"pcx_member_other", "GET", 403},
		{"pcx_member_crm", "GET", 403},
		{"pcx_member_export", "POST", 405}, // only GET is routed at all
		{"pcx_member_export", "DELETE", 405},
	} {
		if code, out := e.call(c.tok, c.method, core.ChangesPath+"?full=1", nil); code != c.want {
			t.Errorf("%s %s %s: %d, want %d (%s)", c.tok, c.method, core.ChangesPath, code, c.want, out)
		}
	}
	// the link reads its own person's records only
	a := e.feed("pcx_member_export", "full=1")
	kinds := map[string]int{}
	for _, c := range a.Changes {
		kinds[c.Kind]++
	}
	got := fmt.Sprint(kinds)
	if want := fmt.Sprint(map[string]int{"client": 3, "invoice": 2, "payment": 1, "time_entry": 3}); got != want {
		t.Fatalf("member's full listing: %s, want %s", got, want)
	}
	if b := e.feed("pcx_owner_export", "full=1"); len(b.Changes) != 0 {
		t.Fatalf("owner's full listing has the member's records: %+v", b.Changes)
	}
}
