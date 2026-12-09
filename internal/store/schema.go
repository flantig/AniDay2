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
	weekday INTEGER,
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
	variant TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(day_key, sha256)
);

CREATE INDEX IF NOT EXISTS idx_entries_day_key ON entries(day_key);
CREATE INDEX IF NOT EXISTS idx_entries_anilist_id ON entries(anilist_id) WHERE anilist_id > 0;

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

CREATE TABLE IF NOT EXISTS anilist_search_cache (
	query_key TEXT PRIMARY KEY,
	items_json TEXT NOT NULL,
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

// applySchema executes base table DDL and runs idempotent column/index
// migrations so pre-existing databases upgrade cleanly on Open.
// Gotcha: partial indexes referencing migrated columns run inside their
// migration helper so CREATE TABLE IF NOT EXISTS on older DBs never fails early.
func applySchema(sqlDB *sql.DB) error {
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		return fmt.Errorf("store: apply schema: %w", err)
	}

	if err := migrateGuildSubscriptions(sqlDB); err != nil {
		return err
	}

	if err := migrateEntries(sqlDB); err != nil {
		return err
	}

	return migrateSubmissions(sqlDB)
}
