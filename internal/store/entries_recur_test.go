package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/store"
)

func TestEntriesWeekdayMigrationRecurrenceNonLeapGuardAndDedupe(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open legacy: %v", err)
	}
	_, err = rawDB.Exec(`CREATE TABLE entries (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		month INTEGER NOT NULL, day INTEGER NOT NULL, day_key TEXT NOT NULL,
		gallery_index INTEGER NOT NULL DEFAULT 0, storage_key TEXT NOT NULL,
		sha256 TEXT NOT NULL, phash TEXT NOT NULL, width INTEGER NOT NULL, height INTEGER NOT NULL,
		is_nsfw INTEGER NOT NULL DEFAULT 0, source_post_id TEXT NOT NULL,
		source_permalink TEXT NOT NULL DEFAULT '', source_author TEXT NOT NULL DEFAULT '',
		source_url TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
		media_type TEXT NOT NULL DEFAULT 'UNKNOWN', anilist_id INTEGER NOT NULL DEFAULT 0,
		anilist_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
		score TEXT NOT NULL DEFAULT '', genres_json TEXT NOT NULL DEFAULT '[]',
		episodes INTEGER NOT NULL DEFAULT 0, chapters INTEGER NOT NULL DEFAULT 0,
		method TEXT NOT NULL DEFAULT 'fallback', created_at TEXT NOT NULL
	)`)
	if err != nil {
		t.Fatalf("create legacy entries: %v", err)
	}
	_ = rawDB.Close()

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open migrated legacy DB: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	insertRow := func(id, month, day int, dayKey string, wd any, sha, title string) {
		t.Helper()
		_, err := db.SQL().Exec(
			`INSERT INTO entries (id, month, day, day_key, weekday, storage_key, sha256, phash, width, height, is_nsfw, source_post_id, title, media_type, created_at)
			VALUES (?, ?, ?, ?, ?, 'k.png', ?, '0123456789abcdef', 800, 600, 0, 'p', ?, 'OTHER', ?)`,
			id, month, day, dayKey, wd, sha, title, now,
		)
		if err != nil {
			t.Fatalf("insert row %d: %v", id, err)
		}
	}

	insertRow(100, 8, 20, "08-20", nil, "sha-aug20", "Fixed Aug 20")
	insertRow(200, 2, 29, "02-29", nil, "sha-feb29", "Leap Archive")
	insertRow(548, 0, 20, "00-20", 4, "sha-simpsons", "The Simpsons")
	insertRow(600, 0, 1, "00-01", 0, "sha-sun1", "Sunday the 1st")
	insertRow(601, 0, 29, "00-29", 0, "sha-sun29", "Sunday the 29th")

	cases := []struct {
		dayKey  string
		year    int
		wantIDs []int64
	}{
		{"08-20", 2026, []int64{100, 548}},
		{"06-20", 2026, nil},
		{"05-20", 2026, nil},
		{"05-20", 2027, []int64{548}},
		{"08-20", 2027, []int64{100}},
		{"01-20", 2028, []int64{548}},
		{"04-20", 2028, []int64{548}},
		{"07-20", 2028, []int64{548}},
		{"02-29", 2026, []int64{200}},
	}
	for _, tc := range cases {
		got, err := db.ListByDayKey(ctx, tc.dayKey, tc.year, false)
		if err != nil || len(got) != len(tc.wantIDs) {
			t.Fatalf("ListByDayKey(%s, %d): len=%d want=%v err=%v", tc.dayKey, tc.year, len(got), tc.wantIDs, err)
		}
		for i, wantID := range tc.wantIDs {
			if got[i].ID != wantID || got[i].DayKey != tc.dayKey {
				t.Fatalf("ListByDayKey(%s, %d)[%d] = (id=%d key=%s month=%d), want id=%d", tc.dayKey, tc.year, i, got[i].ID, got[i].DayKey, got[i].Month, wantID)
			}
		}
	}

	if got, _ := db.ListByDayKey(ctx, "08-20", 2026, false); got[1].Month != 8 || got[1].DayKey != "08-20" {
		t.Fatalf("expected entry 548 normalized to Month=8 DayKey=08-20, got %+v", got[1])
	}
	if idx, total, err := db.EntryIndexInDay(ctx, 548, "08-20", 2026, false); err != nil || idx != 1 || total != 2 {
		t.Fatalf("EntryIndexInDay(548, 08-20, 2026) = (%d, %d, %v), want (1, 2, nil)", idx, total, err)
	}
	dups, err := db.ListPotentialDuplicatesForDay(ctx, "05-20")
	if err != nil || len(dups) != 1 || dups[0].ID != 548 {
		t.Fatalf("ListPotentialDuplicatesForDay(05-20) = %+v err=%v, want [548]", dups, err)
	}
}
