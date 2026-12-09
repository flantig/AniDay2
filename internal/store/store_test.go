package store_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/store"
	_ "modernc.org/sqlite"
)

func TestOpenMigratesLegacyBackfillDB(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")

	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}

	legacySchema := `
	CREATE TABLE guild_subscriptions (
		guild_id TEXT PRIMARY KEY,
		channel_id TEXT NOT NULL,
		post_hour_utc INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1,
		nsfw_enabled INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL
	);
	INSERT INTO guild_subscriptions (guild_id, channel_id, post_hour_utc, enabled, nsfw_enabled, updated_at)
	VALUES ('g1', 'c1', 6, 1, 1, '2026-01-01T00:00:00Z');
	`
	if _, err := raw.Exec(legacySchema); err != nil {
		raw.Close()
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}

	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open on legacy db: %v", err)
	}
	defer db.Close()

	sub, err := db.GetSubscription(context.Background(), "g1")
	if err != nil {
		t.Fatalf("GetSubscription: %v", err)
	}
	if sub == nil {
		t.Fatalf("expected migrated guild subscription, got nil")
	}
	if !sub.Enabled || !sub.NSFWEnabled || sub.ChannelID != "c1" || sub.PostHour != 6 || sub.LastPostedDate != "" {
		t.Fatalf("unexpected migrated subscription: %+v", sub)
	}

	if err := db.MarkPostedDate(context.Background(), "g1", "2026-12-08"); err != nil {
		t.Fatalf("MarkPostedDate after migration: %v", err)
	}

	updated, err := db.GetSubscription(context.Background(), "g1")
	if err != nil {
		t.Fatalf("GetSubscription after MarkPostedDate: %v", err)
	}
	if updated.LastPostedDate != "2026-12-08" {
		t.Fatalf("got last_posted_date=%q want 2026-12-08", updated.LastPostedDate)
	}
}

func TestSubscriptionInvariants(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()

	// SetNSFWEnabled on a new guild must NOT enable /auto.
	if err := db.SetNSFWEnabled(ctx, "g1", true); err != nil {
		t.Fatalf("SetNSFWEnabled: %v", err)
	}

	sub, err := db.GetSubscription(ctx, "g1")
	if err != nil {
		t.Fatalf("GetSubscription: %v", err)
	}
	if sub == nil || sub.Enabled || sub.ChannelID != "" || !sub.NSFWEnabled {
		t.Fatalf("unexpected subscription after SetNSFWEnabled: %+v", sub)
	}

	enabledSubs, err := db.ListEnabledSubscriptions(ctx)
	if err != nil {
		t.Fatalf("ListEnabledSubscriptions: %v", err)
	}
	if len(enabledSubs) != 0 {
		t.Fatalf("expected 0 enabled subscriptions, got %d", len(enabledSubs))
	}

	// SetAutoChannel must preserve nsfw_enabled and last_posted_date.
	if err := db.MarkPostedDate(ctx, "g1", "2026-12-08"); err != nil {
		t.Fatalf("MarkPostedDate: %v", err)
	}
	if err := db.SetAutoChannel(ctx, "g1", "chan-1", 6); err != nil {
		t.Fatalf("SetAutoChannel: %v", err)
	}

	sub, err = db.GetSubscription(ctx, "g1")
	if err != nil {
		t.Fatalf("GetSubscription after SetAutoChannel: %v", err)
	}
	if !sub.Enabled || sub.ChannelID != "chan-1" || sub.PostHour != 6 {
		t.Fatalf("auto settings not applied: %+v", sub)
	}
	if !sub.NSFWEnabled {
		t.Fatalf("SetAutoChannel reset nsfw_enabled to false")
	}
	if sub.LastPostedDate != "2026-12-08" {
		t.Fatalf("SetAutoChannel reset last_posted_date to %q", sub.LastPostedDate)
	}

	// DisableAuto returns true once, then false, while preserving nsfw_enabled.
	wasActive, err := db.DisableAuto(ctx, "g1")
	if err != nil || !wasActive {
		t.Fatalf("first DisableAuto: wasActive=%v err=%v", wasActive, err)
	}

	wasActive, err = db.DisableAuto(ctx, "g1")
	if err != nil || wasActive {
		t.Fatalf("second DisableAuto: wasActive=%v err=%v", wasActive, err)
	}

	sub, err = db.GetSubscription(ctx, "g1")
	if err != nil {
		t.Fatalf("GetSubscription after DisableAuto: %v", err)
	}
	if sub.Enabled || !sub.NSFWEnabled {
		t.Fatalf("DisableAuto did not preserve nsfw_enabled: %+v", sub)
	}

	// DeleteGuild removes the row completely.
	if err := db.DeleteGuild(ctx, "g1"); err != nil {
		t.Fatalf("DeleteGuild: %v", err)
	}
	sub, err = db.GetSubscription(ctx, "g1")
	if err != nil || sub != nil {
		t.Fatalf("expected nil subscription after DeleteGuild, got sub=%+v err=%v", sub, err)
	}
}

func TestEntriesFilteringRandomAndIndex(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	id1 := insertTestEntry(t, db, "12-08", "sha-1", "SFW First", false)
	id2 := insertTestEntry(t, db, "12-08", "sha-2", "NSFW Second", true)
	id3 := insertTestEntry(t, db, "12-08", "sha-3", "SFW Third", false)

	sfwEntries, err := db.ListByDayKey(ctx, "12-08", 2026, false)
	if err != nil {
		t.Fatalf("ListByDayKey SFW: %v", err)
	}
	if len(sfwEntries) != 2 || sfwEntries[0].ID != id1 || sfwEntries[1].ID != id3 {
		t.Fatalf("unexpected SFW entries: %+v", sfwEntries)
	}

	allEntries, err := db.ListByDayKey(ctx, "12-08", 2026, true)
	if err != nil {
		t.Fatalf("ListByDayKey NSFW: %v", err)
	}
	if len(allEntries) != 3 || allEntries[1].ID != id2 || !allEntries[1].IsNSFW {
		t.Fatalf("unexpected all entries: %+v", allEntries)
	}

	idx, total, err := db.EntryIndexInDay(ctx, id3, "12-08", 2026, false)
	if err != nil || idx != 1 || total != 2 {
		t.Fatalf("EntryIndexInDay SFW got (%d,%d,%v) want (1,2,nil)", idx, total, err)
	}

	idx, total, err = db.EntryIndexInDay(ctx, id3, "12-08", 2026, true)
	if err != nil || idx != 2 || total != 3 {
		t.Fatalf("EntryIndexInDay NSFW got (%d,%d,%v) want (2,3,nil)", idx, total, err)
	}

	for range 10 {
		entry, err := db.RandomEntry(ctx, false)
		if err != nil || entry == nil {
			t.Fatalf("RandomEntry SFW: entry=%+v err=%v", entry, err)
		}
		if entry.IsNSFW {
			t.Fatalf("RandomEntry(includeNSFW=false) returned NSFW entry %d", entry.ID)
		}
	}
}

func TestRandomEntryOnlyNSFWFilteredOut(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	insertTestEntry(t, db, "05-01", "sha-nsfw", "NSFW Only", true)

	entry, err := db.RandomEntry(ctx, false)
	if err != nil || entry != nil {
		t.Fatalf("expected nil SFW random entry, got entry=%+v err=%v", entry, err)
	}

	entry, err = db.RandomEntry(ctx, true)
	if err != nil || entry == nil || !entry.IsNSFW {
		t.Fatalf("expected NSFW random entry, got entry=%+v err=%v", entry, err)
	}
}

func TestLocalStoreReadAndPublicURL(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "images", "12-08", "sample.png")
	if err := os.MkdirAll(filepath.Dir(imgPath), 0o755); err != nil {
		t.Fatalf("mkdir images: %v", err)
	}
	if err := os.WriteFile(imgPath, []byte("png-bytes"), 0o644); err != nil {
		t.Fatalf("write sample image: %v", err)
	}

	local := store.NewLocalStore(dir, "")
	if local.UsesPublicURL() {
		t.Fatalf("expected UsesPublicURL=false")
	}

	data, err := local.Read(context.Background(), "12-08/sample.png")
	if err != nil || string(data) != "png-bytes" {
		t.Fatalf("Read valid key: data=%q err=%v", string(data), err)
	}

	if _, err := local.Read(context.Background(), "../escape.png"); err == nil {
		t.Fatalf("expected traversal error for ../escape.png")
	}
	if _, err := local.Read(context.Background(), "/etc/passwd"); err == nil {
		t.Fatalf("expected error for absolute path")
	}

	r2 := store.NewLocalStore(dir, "https://cdn.example.com/")
	if !r2.UsesPublicURL() {
		t.Fatalf("expected UsesPublicURL=true")
	}
	if got := r2.PublicURL("12-08/sample.png"); got != "https://cdn.example.com/12-08/sample.png" {
		t.Fatalf("PublicURL got %q", got)
	}
}

func insertTestEntry(t *testing.T, db *store.DB, dayKey, sha, title string, nsfw bool) int64 {
	t.Helper()

	nsfwInt := 0
	if nsfw {
		nsfwInt = 1
	}

	res, err := db.SQL().Exec(
		`INSERT INTO entries (
			month, day, day_key, storage_key, sha256, phash, width, height,
			is_nsfw, source_post_id, title, media_type, genres_json, created_at
		) VALUES (12, 8, ?, ?, ?, '0', 800, 600, ?, 'p1', ?, 'ANIME', '["Comedy"]', ?)`,
		dayKey,
		dayKey+"/"+sha+".png",
		sha,
		nsfwInt,
		title,
		time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		t.Fatalf("insert test entry: %v", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("last insert id: %v", err)
	}

	return id
}
