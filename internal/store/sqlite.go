package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const sqlitePragmas = "_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

type DB struct {
	sql *sql.DB
}

// Open opens or creates the SQLite database with WAL mode, 10s busy timeout,
// foreign keys, and NORMAL synchronous pragmas, applies the schema, and runs
// idempotent migrations. Pins MaxOpenConns(1) to serialize writes and avoid
// SQLITE_BUSY; passing ":memory:" skips parent directory creation.
func Open(dbPath string) (*DB, error) {
	if dbPath == "" {
		return nil, errors.New("store: empty db path")
	}

	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("store: create db dir: %w", err)
		}
	}

	dsn := (&url.URL{
		Scheme:   "file",
		Opaque:   dbPath,
		RawQuery: sqlitePragmas,
	}).String()

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}

	sqlDB.SetMaxOpenConns(1)

	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: ping sqlite: %w", err)
	}

	if err := applySchema(sqlDB); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return &DB{sql: sqlDB}, nil
}

func (db *DB) Close() error {
	return db.sql.Close()
}

func (db *DB) SQL() *sql.DB {
	return db.sql
}

// withImmediateTx acquires a pinned *sql.Conn, opens a BEGIN IMMEDIATE write
// transaction, executes fn, and commits on nil error. Rolls back using a fresh
// background context if fn or COMMIT fails so canceled callers never leak locks.
func (db *DB) withImmediateTx(ctx context.Context, fn func(conn *sql.Conn) error) error {
	conn, err := db.sql.Conn(ctx)
	if err != nil {
		return fmt.Errorf("store: acquire sqlite conn: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return fmt.Errorf("store: begin immediate tx: %w", err)
	}

	if err := fn(conn); err != nil {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		return err
	}

	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
		return fmt.Errorf("store: commit immediate tx: %w", err)
	}

	return nil
}

// formatTime encodes t as UTC RFC3339Nano text for SQLite storage, substituting
// time.Now().UTC() when t is the zero value.
func formatTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now().UTC()
	}

	return t.UTC().Format(time.RFC3339Nano)
}

// parseTime decodes a UTC RFC3339Nano string from SQLite, returning the zero
// time.Time on empty or malformed input instead of failing row scans.
func parseTime(raw string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}

	return t.UTC()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}

	return 0
}

// marshalGenres encodes a genre slice as JSON for SQLite storage, normalizing
// nil or empty slices to "[]" so columns never store JSON "null".
func marshalGenres(genres []string) string {
	if len(genres) == 0 {
		return "[]"
	}

	raw, err := json.Marshal(genres)
	if err != nil {
		return "[]"
	}

	return string(raw)
}
