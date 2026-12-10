// Package store provides SQLite persistence for go-sbx: app-side metadata
// (notes, tags, pins, settings) and the operation history log. Runtime sandbox
// state belongs to sbx/sandboxd; see plan.md section 1 for the source-of-truth
// split — this package caches runtime state but never treats it as authoritative.
package store

import (
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" database/sql driver
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// DefaultPath returns the location of the application database. It honours the
// GO_SBX_DB environment variable (useful for development and throwaway runs)
// and otherwise places the database under the per-user config directory.
func DefaultPath() (string, error) {
	if p := os.Getenv("GO_SBX_DB"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate user config dir: %w", err)
	}
	dir = filepath.Join(dir, "go-sbx")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create config dir: %w", err)
	}
	return filepath.Join(dir, "go-sbx.db"), nil
}

// Open opens (creating if necessary) the database at path and applies the
// connection pragmas go-sbx relies on: WAL mode for concurrent readers, and a
// busy timeout so brief writer contention surfaces as a wait rather than an
// immediate SQLITE_BUSY error.
func Open(path string) (*sql.DB, error) {
	dsn := "file:" + path + "?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	// Ping once so configuration errors surface here instead of on first query.
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping database %s: %w", path, err)
	}
	return db, nil
}

// Store wraps the application database.
type Store struct {
	db *sql.DB
}

// New opens the database at path and brings its schema up to date.
func New(path string) (*Store, error) {
	db, err := Open(path)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the underlying database handle.
func (s *Store) Close() error { return s.db.Close() }

// migrate applies any embedded migrations not yet recorded in schema_migrations.
// Files are named NNNN_name.sql; zero padding keeps ReadDir order == version order.
func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		version, err := strconv.Atoi(strings.SplitN(e.Name(), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("parse migration version %q: %w", e.Name(), err)
		}
		var applied int
		err = s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", version, err)
		}
		if applied > 0 {
			continue
		}
		sqlBytes, err := migrationsFS.ReadFile("migrations/" + e.Name())
		if err != nil {
			return fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		tx, err := s.db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", version, err)
		}
		if _, err := tx.Exec(string(sqlBytes)); err != nil {
			tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", e.Name(), err)
		}
		if _, err := tx.Exec(
			`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
			version, e.Name(), time.Now().UTC().Format(time.RFC3339),
		); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", version, err)
		}
	}
	return nil
}

// RuntimeInfo is the subset of sandbox state that comes from `sbx ls`.
type RuntimeInfo struct {
	Name      string
	Agent     string
	Workspace string
	State     string
}

// Reconcile upserts every sandbox seen in the latest listing and marks rows
// absent from it as missing. App-side columns (display_name, notes, tags,
// pinned) are never touched here.
func (s *Store) Reconcile(seen []RuntimeInfo) error {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin reconcile: %w", err)
	}
	defer tx.Rollback() // no-op once Commit succeeds

	upsert := `INSERT INTO sandboxes
		(name, agent, workspace, last_known_state, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
			agent            = excluded.agent,
			workspace        = excluded.workspace,
			last_known_state = excluded.last_known_state,
			last_seen_at     = excluded.last_seen_at`
	for _, r := range seen {
		if _, err := tx.Exec(upsert, r.Name, r.Agent, r.Workspace, r.State, now, now); err != nil {
			return fmt.Errorf("upsert sandbox %q: %w", r.Name, err)
		}
	}
	// Anything previously known but absent from this listing is gone (or
	// renamed); keep the row for history/notes but flag it.
	markMissing := `UPDATE sandboxes SET last_known_state = 'missing' WHERE last_known_state != 'missing'`
	args := make([]any, 0, len(seen))
	if len(seen) > 0 {
		placeholders := make([]string, len(seen))
		for i, r := range seen {
			placeholders[i] = "?"
			args = append(args, r.Name)
		}
		markMissing += " AND name NOT IN (" + strings.Join(placeholders, ",") + ")"
	}
	if _, err := tx.Exec(markMissing, args...); err != nil {
		return fmt.Errorf("mark missing sandboxes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reconcile: %w", err)
	}
	return nil
}

// Record is a full sandbox row: cached runtime state plus app-side metadata.
type Record struct {
	Name           string
	Agent          string
	Workspace      string
	DisplayName    string
	Notes          string
	Tags           string
	Pinned         bool
	LastKnownState string
	FirstSeenAt    string
	LastSeenAt     string
}

func scanRecord(rows *sql.Rows) (Record, error) {
	var r Record
	var pinned int
	err := rows.Scan(&r.Name, &r.Agent, &r.Workspace, &r.DisplayName, &r.Notes, &r.Tags,
		&pinned, &r.LastKnownState, &r.FirstSeenAt, &r.LastSeenAt)
	r.Pinned = pinned != 0
	return r, err
}

const recordColumns = `name, agent, workspace, display_name, notes, tags, pinned,
	last_known_state, first_seen_at, last_seen_at`

// Records returns all known sandboxes, pinned first then by name.
func (s *Store) Records() ([]Record, error) {
	rows, err := s.db.Query(`SELECT ` + recordColumns + ` FROM sandboxes ORDER BY pinned DESC, name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list records: %w", err)
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		r, err := scanRecord(rows)
		if err != nil {
			return nil, fmt.Errorf("scan record: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Record returns one sandbox row. Returns sql.ErrNoRows when unknown.
func (s *Store) Record(name string) (Record, error) {
	rows, err := s.db.Query(`SELECT `+recordColumns+` FROM sandboxes WHERE name = ?`, name)
	if err != nil {
		return Record{}, fmt.Errorf("get record %q: %w", name, err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return Record{}, err
		}
		return Record{}, sql.ErrNoRows
	}
	return scanRecord(rows)
}

// Setting returns the stored value for key, or fallback when unset.
func (s *Store) Setting(key, fallback string) (string, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return fallback, nil
	}
	if err != nil {
		return "", fmt.Errorf("get setting %q: %w", key, err)
	}
	return value, nil
}

// SetSetting stores value for key, replacing any existing entry.
func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	if err != nil {
		return fmt.Errorf("set setting %q: %w", key, err)
	}
	return nil
}

// SetMetadata updates the app-side fields for a sandbox row (display name,
// notes, tags, pin). Runtime columns are untouched. Errors when the sandbox
// is unknown.
func (s *Store) SetMetadata(name, displayName, notes, tags string, pinned bool) error {
	pinnedInt := 0
	if pinned {
		pinnedInt = 1
	}
	res, err := s.db.Exec(
		`UPDATE sandboxes SET display_name = ?, notes = ?, tags = ?, pinned = ? WHERE name = ?`,
		displayName, notes, tags, pinnedInt, name,
	)
	if err != nil {
		return fmt.Errorf("set metadata %q: %w", name, err)
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		return fmt.Errorf("unknown sandbox %q", name)
	}
	return nil
}
