package store

import (
	"context"
	"database/sql"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
)

// Changes is the change feed (Pocket Core docs/changes.md): what changed in a
// person's export since a reader's cursor, deletions included. Every person is
// their own business here, so a record's owner is its user_id (as text), and
// the kinds are the export's own lists: clients, invoices (with their items,
// payments and attachments inside), payments and time entries.
//
// Each element of the export also carries joined or computed fields, so the
// tables they come from are journalled too and fanned out to the records they
// show up in:
//
//   - a client carries its invoice count, outstanding and total billed (from
//     its invoices' status, total and amount paid);
//   - an invoice carries its client's name, its items, its payments and its
//     attachments;
//   - a payment carries its invoice's number and its client's name;
//   - a time entry carries its client's name.
//
// A client with invoices is never deleted (it is archived), and a client's
// time entries are deleted before the client, so the client fan-outs only
// follow a rename. An invoice's payments go with it (ON DELETE CASCADE): the
// invoice → payment fan-out names them before the row goes.
var Changes = &core.ChangeFeed{Sources: []core.ChangeSource{
	{Kind: "client", Table: "clients", ID: "{row}.id", Owner: "{row}.user_id"},
	{Kind: "client", Table: "invoices", ID: "{row}.client_id", Owner: "{row}.user_id",
		Columns: []string{"client_id", "status", "total", "amount_paid", "user_id"}},

	{Kind: "invoice", Table: "invoices", ID: "{row}.id", Owner: "{row}.user_id"},
	{Kind: "invoice", Table: "invoice_items", ID: "{row}.invoice_id", Owner: "(SELECT user_id FROM invoices WHERE id = {row}.invoice_id)"},
	{Kind: "invoice", Table: "payments", ID: "{row}.invoice_id", Owner: "(SELECT user_id FROM invoices WHERE id = {row}.invoice_id)"},
	{Kind: "invoice", Table: "attachments", ID: "{row}.invoice_id", Owner: "(SELECT user_id FROM invoices WHERE id = {row}.invoice_id)"},
	{Kind: "invoice", Table: "clients", Columns: []string{"name"},
		Rows: "SELECT i.user_id AS owner, i.id AS id FROM invoices i WHERE i.client_id = {row}.id"},

	{Kind: "payment", Table: "payments", ID: "{row}.id", Owner: "{row}.user_id"},
	{Kind: "payment", Table: "invoices", Columns: []string{"number", "client_id", "user_id"},
		Rows: "SELECT p.user_id AS owner, p.id AS id FROM payments p WHERE p.invoice_id = {row}.id"},
	{Kind: "payment", Table: "clients", Columns: []string{"name"},
		Rows: "SELECT p.user_id AS owner, p.id AS id FROM payments p JOIN invoices i ON i.id = p.invoice_id WHERE i.client_id = {row}.id"},

	{Kind: "time_entry", Table: "time_entries", ID: "{row}.id", Owner: "{row}.user_id"},
	{Kind: "time_entry", Table: "clients", Columns: []string{"name"},
		Rows: "SELECT t.user_id AS owner, t.id AS id FROM time_entries t WHERE t.client_id = {row}.id"},
}}

// installChanges (re)creates the change journal's triggers; Open calls it after
// the migrations (a table rebuild drops its triggers).
func (s *Store) installChanges(ctx context.Context) error {
	return Changes.Install(ctx, s.DB)
}

// dropChangeTriggers removes the journal's triggers (installChanges recreates them).
func dropChangeTriggers(db *sql.DB) error {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'pocket_changes_%'`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, n := range names {
		if _, err := db.Exec(`DROP TRIGGER IF EXISTS "` + n + `"`); err != nil {
			return err
		}
	}
	return nil
}
