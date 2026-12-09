package store

import (
	"database/sql"
	"fmt"
)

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

// migrateEntries adds weekday and variant columns to pre-existing entries
// tables and ensures the recurrence and anilist_id partial indexes exist on
// both fresh and migrated databases.
func migrateEntries(sqlDB *sql.DB) error {
	columns := []struct{ name, ddl string }{
		{"weekday", `ALTER TABLE entries ADD COLUMN weekday INTEGER`},
		{"variant", `ALTER TABLE entries ADD COLUMN variant TEXT NOT NULL DEFAULT ''`},
	}
	for _, c := range columns {
		if err := addColumnIfMissing(sqlDB, "entries", c.name, c.ddl); err != nil {
			return err
		}
	}

	indexes := []struct{ name, ddl string }{
		{
			"idx_entries_weekday_day",
			`CREATE INDEX IF NOT EXISTS idx_entries_weekday_day ON entries(weekday, day) WHERE weekday IS NOT NULL`,
		},
		{
			"idx_entries_anilist_id",
			`CREATE INDEX IF NOT EXISTS idx_entries_anilist_id ON entries(anilist_id) WHERE anilist_id > 0`,
		},
	}
	for _, idx := range indexes {
		if _, err := sqlDB.Exec(idx.ddl); err != nil {
			return fmt.Errorf("store: create %s: %w", idx.name, err)
		}
	}

	return nil
}

// migrateSubmissions adds source and submit_day to submissions tables created
// before web submissions, then creates the one-per-user-per-day partial
// unique index. Rows with an empty submit_day stay outside the index.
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

	_, err := sqlDB.Exec(
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_submissions_user_day
		ON submissions(submitter_id, submit_day)
		WHERE submit_day != ''`,
	)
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
