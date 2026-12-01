package store

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func changeTriggers(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE type = 'trigger' AND name LIKE 'pocket_changes_%'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A table rebuild (a "-- pragma: no-transaction" migration, like 0005) runs on a
// database that already has the change feed's triggers, and Open puts them back.
func TestChangeTriggersSurviveARebuild(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := Open(path, log)
	if err != nil {
		t.Fatal(err)
	}
	want := changeTriggers(t, s.DB)
	if want != 3*len(Changes.Sources) {
		t.Fatalf("%d triggers, want %d", want, 3*len(Changes.Sources))
	}
	// rebuild invoices, which the triggers on invoice_items, payments and attachments name
	var cols string
	if err := s.DB.QueryRow(`SELECT group_concat(name, ', ') FROM pragma_table_info('invoices')`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	var ddl string
	if err := s.DB.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'invoices'`).Scan(&ddl); err != nil {
		t.Fatal(err)
	}
	body := `CREATE TABLE invoices_new ` + ddl[strings.Index(ddl, "("):] + `;
INSERT INTO invoices_new (` + cols + `) SELECT ` + cols + ` FROM invoices;
DROP TABLE invoices;
ALTER TABLE invoices_new RENAME TO invoices;`
	if err := s.runUnsafeMigration("9999_rebuild_test.sql", body); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path, log)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := changeTriggers(t, s.DB); got != want {
		t.Fatalf("%d triggers after the rebuild, want %d", got, want)
	}
	// and they journal again
	ctx := context.Background()
	uid := testUser(t, s, "owner@example.com")
	c := &Client{Name: "Acme", Currency: "EUR"}
	if err := s.CreateClient(ctx, uid, c); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM pocket_changes WHERE kind = 'client'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("journal after the rebuild: %d %v", n, err)
	}
}
