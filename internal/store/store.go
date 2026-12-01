// Package store wraps the SQLite database, migrations and all queries.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store is the database handle.
type Store struct {
	DB  *sql.DB
	log *slog.Logger
}

// Open opens (and creates if needed) the SQLite database and runs migrations.
func Open(path string, log *slog.Logger) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite works best with a single writer.
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(0)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	s := &Store{DB: db, log: log}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	if err := s.installChanges(context.Background()); err != nil {
		return nil, err
	}
	if err := s.AdoptOrphans(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) migrate() error { return s.migrateBefore("") }

// migrateBefore applies pending migrations whose name sorts before stop ("" = all).
func (s *Store) migrateBefore(stop string) error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	dropped := false
	for _, name := range names {
		if stop != "" && name >= stop {
			break
		}
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(1) FROM schema_migrations WHERE name = ?`, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		if !dropped {
			// the change feed's triggers name other tables: a table rebuilt
			// here would fail while they are in; Install puts them back
			if err := core.DropChangeTriggers(context.Background(), s.DB); err != nil {
				return err
			}
			dropped = true
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if strings.Contains(string(body), "-- pragma: no-transaction") {
			// Table rebuilds must run with foreign keys off and outside a transaction,
			// otherwise DROP TABLE would cascade into child rows.
			if err := s.runUnsafeMigration(name, string(body)); err != nil {
				return err
			}
			continue
		}
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, Now()); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		s.log.Info("applied migration", "name", name)
	}
	return nil
}

func (s *Store) runUnsafeMigration(name, body string) error {
	// The change feed's triggers name other tables (changes.go): with them in place,
	// renaming a rebuilt table into place fails ("error in trigger … no such table").
	// A rebuild only copies rows; Open puts the triggers back after the migrations.
	if err := dropChangeTriggers(s.DB); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer s.DB.Exec(`PRAGMA foreign_keys = ON`)
	if _, err := s.DB.Exec(body); err != nil {
		return fmt.Errorf("migration %s: %w", name, err)
	}
	rows, err := s.DB.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	violations := 0
	for rows.Next() {
		violations++
	}
	rows.Close()
	if violations > 0 {
		return fmt.Errorf("migration %s: %d foreign key violations after rebuild", name, violations)
	}
	if _, err := s.DB.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`, name, Now()); err != nil {
		return err
	}
	s.log.Info("applied migration", "name", name)
	return nil
}

// Now returns the current UTC time formatted for storage.
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// Today returns today's date (local) as YYYY-MM-DD.
func Today() string { return time.Now().Format("2006-01-02") }

// Backup writes a consistent copy of the database to dst using VACUUM INTO.
func (s *Store) Backup(ctx context.Context, dst string) error {
	_ = os.Remove(dst)
	_, err := s.DB.ExecContext(ctx, `VACUUM INTO ?`, dst)
	return err
}

// Tx runs fn inside a transaction.
func (s *Store) Tx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = sql.ErrNoRows

// NullStr converts an empty string to NULL.
func NullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// notFoundIfNone turns an UPDATE/DELETE that touched no row into ErrNotFound, so a record
// owned by someone else behaves exactly like one that does not exist.
func notFoundIfNone(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// inIDs is " AND col IN (?, …)" with its arguments; no ids matches nothing.
func inIDs(col string, ids []int64) (string, []any) {
	if len(ids) == 0 {
		return ` AND 0`, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return ` AND ` + col + ` IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`, args
}

// NullInt converts 0 to NULL.
func NullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}
