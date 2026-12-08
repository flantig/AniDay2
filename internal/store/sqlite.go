package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const sqlitePragmas = "_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"

const schemaSQL = `
CREATE TABLE IF NOT EXISTS entries (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	month INTEGER NOT NULL,
	day INTEGER NOT NULL,
	day_key TEXT NOT NULL,
	gallery_index INTEGER NOT NULL DEFAULT 0,
	storage_key TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	phash TEXT NOT NULL,
	width INTEGER NOT NULL,
	height INTEGER NOT NULL,
	is_nsfw INTEGER NOT NULL DEFAULT 0,
	source_post_id TEXT NOT NULL,
	source_permalink TEXT NOT NULL DEFAULT '',
	source_author TEXT NOT NULL DEFAULT '',
	source_url TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	media_type TEXT NOT NULL DEFAULT 'UNKNOWN',
	anilist_id INTEGER NOT NULL DEFAULT 0,
	anilist_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	score TEXT NOT NULL DEFAULT '',
	genres_json TEXT NOT NULL DEFAULT '[]',
	episodes INTEGER NOT NULL DEFAULT 0,
	chapters INTEGER NOT NULL DEFAULT 0,
	method TEXT NOT NULL DEFAULT 'fallback',
	created_at TEXT NOT NULL,
	UNIQUE(day_key, sha256)
);

CREATE INDEX IF NOT EXISTS idx_entries_day_key ON entries(day_key);

CREATE TABLE IF NOT EXISTS guild_subscriptions (
	guild_id TEXT PRIMARY KEY,
	channel_id TEXT NOT NULL,
	post_hour_utc INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	nsfw_enabled INTEGER NOT NULL DEFAULT 0,
	last_posted_date TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);
`

type DB struct {
	sql *sql.DB
}

// Open opens or creates the SQLite database with WAL mode, 10s busy timeout,
// foreign keys, and NORMAL synchronous pragmas, applies schemaSQL, and runs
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

	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("store: apply schema: %w", err)
	}

	if err := migrateGuildSubscriptions(sqlDB); err != nil {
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

// migrateGuildSubscriptions adds last_posted_date to databases created by
// aniday-backfill before AniDay2 added daily-post tracking. Safe to run
// repeatedly on every Open.
func migrateGuildSubscriptions(sqlDB *sql.DB) error {
	hasCol, err := tableHasColumn(sqlDB, "guild_subscriptions", "last_posted_date")
	if err != nil {
		return fmt.Errorf("store: inspect guild_subscriptions: %w", err)
	}

	if hasCol {
		return nil
	}

	_, err = sqlDB.Exec(
		`ALTER TABLE guild_subscriptions ADD COLUMN last_posted_date TEXT NOT NULL DEFAULT ''`,
	)
	if err != nil {
		return fmt.Errorf("store: add last_posted_date column: %w", err)
	}

	return nil
}

// tableHasColumn queries PRAGMA table_info(<table>) to check whether column
// exists. Callers must only pass trusted static table names because table is
// interpolated directly into the PRAGMA statement.
func tableHasColumn(sqlDB *sql.DB, table, column string) (bool, error) {
	rows, err := sqlDB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)

		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			return false, err
		}

		if name == column {
			return true, nil
		}
	}

	return false, rows.Err()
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
