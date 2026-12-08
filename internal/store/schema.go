package store

import (
	"database/sql"
	"fmt"
)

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

CREATE TABLE IF NOT EXISTS anilist_cache (
	lookup_key TEXT PRIMARY KEY,
	media_json TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS submissions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	status TEXT NOT NULL DEFAULT 'pending',
	month INTEGER NOT NULL,
	day INTEGER NOT NULL,
	day_key TEXT NOT NULL,
	pending_key TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL,
	phash TEXT NOT NULL,
	width INTEGER NOT NULL,
	height INTEGER NOT NULL,
	is_nsfw INTEGER NOT NULL DEFAULT 0,
	submitter_id TEXT NOT NULL,
	submitter_name TEXT NOT NULL DEFAULT '',
	source_guild_id TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL DEFAULT '',
	media_type TEXT NOT NULL DEFAULT 'UNKNOWN',
	anilist_id INTEGER NOT NULL DEFAULT 0,
	anilist_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	score TEXT NOT NULL DEFAULT '',
	genres_json TEXT NOT NULL DEFAULT '[]',
	episodes INTEGER NOT NULL DEFAULT 0,
	chapters INTEGER NOT NULL DEFAULT 0,
	review_channel_id TEXT NOT NULL DEFAULT '',
	review_message_id TEXT NOT NULL DEFAULT '',
	source TEXT NOT NULL DEFAULT 'discord',
	submit_day TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_submissions_pending_day_sha
	ON submissions(day_key, sha256)
	WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_submissions_status_day
	ON submissions(status, day_key);

CREATE TABLE IF NOT EXISTS r2_storage_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	stored_bytes INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS r2_monthly_ops (
	month_key TEXT PRIMARY KEY,
	class_a_ops INTEGER NOT NULL DEFAULT 0,
	class_b_ops INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);
`

// applySchema executes the idempotent DDL and runs incremental migrations for
// databases originally created by aniday-backfill. Safe to invoke on every Open.
func applySchema(sqlDB *sql.DB) error {
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		return fmt.Errorf("store: apply schema: %w", err)
	}

	if err := migrateGuildSubscriptions(sqlDB); err != nil {
		return err
	}

	return migrateSubmissions(sqlDB)
}

// migrateGuildSubscriptions adds last_posted_date to databases created by
// aniday-backfill before AniDay2 added daily-post tracking. Safe to run
// repeatedly on every Open.
func migrateGuildSubscriptions(sqlDB *sql.DB) error {
	return addColumnIfMissing(
		sqlDB,
		"guild_subscriptions",
		"last_posted_date",
		`ALTER TABLE guild_subscriptions ADD COLUMN last_posted_date TEXT NOT NULL DEFAULT ''`,
	)
}

// migrateSubmissions adds source and submit_day to submissions tables created
// before web submissions, then creates the one-per-user-per-day partial
// unique index. The index is created here rather than in schemaSQL because
// on an old database it must run after the ALTER TABLE. Rows with an empty
// submit_day (all legacy rows) are outside the index. Safe on every Open.
func migrateSubmissions(sqlDB *sql.DB) error {
	columns := []struct{ name, ddl string }{
		{"source", `ALTER TABLE submissions ADD COLUMN source TEXT NOT NULL DEFAULT 'discord'`},
		{"submit_day", `ALTER TABLE submissions ADD COLUMN submit_day TEXT NOT NULL DEFAULT ''`},
	}
	for _, c := range columns {
		if err := addColumnIfMissing(sqlDB, "submissions", c.name, c.ddl); err != nil {
			return err
		}
	}

	_, err := sqlDB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_submissions_user_day
		ON submissions(submitter_id, submit_day)
		WHERE submit_day != ''`)
	if err != nil {
		return fmt.Errorf("store: create idx_submissions_user_day: %w", err)
	}

	return nil
}

// addColumnIfMissing runs ddl (an ALTER TABLE ... ADD COLUMN) only when
// table lacks column, so migrations stay idempotent. table must be a trusted
// static name because tableHasColumn interpolates it.
func addColumnIfMissing(sqlDB *sql.DB, table, column, ddl string) error {
	hasCol, err := tableHasColumn(sqlDB, table, column)
	if err != nil {
		return fmt.Errorf("store: inspect %s: %w", table, err)
	}
	if hasCol {
		return nil
	}

	if _, err := sqlDB.Exec(ddl); err != nil {
		return fmt.Errorf("store: add %s.%s column: %w", table, column, err)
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
