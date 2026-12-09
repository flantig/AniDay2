package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

func TestSubmissionsCapsDuplicatesAndLifecycle(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()

	sub1 := sampleSubmission("u1", "sha-aaa", "12-08", "1_sha-aaa.png")
	id1, err := db.CreateSubmission(ctx, &sub1, 2, 1)
	if err != nil || id1 <= 0 {
		t.Fatalf("CreateSubmission sub1: id=%d err=%v", id1, err)
	}

	// Duplicate pending (day_key, sha256) by another user hits partial unique index.
	dupSub := sampleSubmission("u2", "sha-aaa", "12-08", "2_sha-aaa.png")
	if _, err := db.CreateSubmission(ctx, &dupSub, 10, 5); !errors.Is(err, store.ErrDuplicatePending) {
		t.Fatalf("expected ErrDuplicatePending, got %v", err)
	}

	// Same user hitting per-user cap gets ErrUserPendingLimit.
	userOver := sampleSubmission("u1", "sha-bbb", "12-09", "3_sha-bbb.png")
	if _, err := db.CreateSubmission(ctx, &userOver, 10, 1); !errors.Is(err, store.ErrUserPendingLimit) {
		t.Fatalf("expected ErrUserPendingLimit, got %v", err)
	}

	// Second user fills global cap of 2.
	sub2 := sampleSubmission("u2", "sha-ccc", "12-08", "4_sha-ccc.png")
	id2, err := db.CreateSubmission(ctx, &sub2, 2, 2)
	if err != nil {
		t.Fatalf("CreateSubmission sub2: %v", err)
	}

	// Third user hits global cap of 2.
	globalOver := sampleSubmission("u3", "sha-ddd", "12-08", "5_sha-ddd.png")
	if _, err := db.CreateSubmission(ctx, &globalOver, 2, 2); !errors.Is(err, store.ErrPendingQueueFull) {
		t.Fatalf("expected ErrPendingQueueFull, got %v", err)
	}

	// SetSubmissionReviewMessage and ListPendingByDayKey.
	if err := db.SetSubmissionReviewMessage(ctx, id1, "rev-ch", "rev-msg-1"); err != nil {
		t.Fatalf("SetSubmissionReviewMessage: %v", err)
	}
	pending, err := db.ListPendingByDayKey(ctx, "12-08")
	if err != nil || len(pending) != 2 || pending[0].ReviewMessageID != "rev-msg-1" {
		t.Fatalf("ListPendingByDayKey: len=%d err=%v items=%+v", len(pending), err, pending)
	}

	// UpdatePendingSubmission edits metadata while preserving pending_key when omitted.
	edited := *cloneSub(pending[0])
	edited.Title = "Frieren: Beyond Journey's End"
	edited.PendingKey = ""
	edited.IsNSFW = true
	if err := db.UpdatePendingSubmission(ctx, edited); err != nil {
		t.Fatalf("UpdatePendingSubmission: %v", err)
	}

	loaded, err := db.GetSubmission(ctx, id1)
	if err != nil || loaded == nil {
		t.Fatalf("GetSubmission: sub=%+v err=%v", loaded, err)
	}
	if loaded.Title != "Frieren: Beyond Journey's End" || loaded.PendingKey != "1_sha-aaa.png" || !loaded.IsNSFW {
		t.Fatalf("unexpected updated submission: %+v", loaded)
	}

	// RejectSubmission transitions status, returns pending_key, and frees up re-submission.
	pKey, err := db.RejectSubmission(ctx, id2)
	if err != nil || pKey != "4_sha-ccc.png" {
		t.Fatalf("RejectSubmission = (%q, %v)", pKey, err)
	}
	if _, err := db.RejectSubmission(ctx, id2); !errors.Is(err, store.ErrSubmissionNotPending) {
		t.Fatalf("second RejectSubmission expected ErrSubmissionNotPending, got %v", err)
	}
	if err := db.UpdatePendingSubmission(ctx, models.Submission{ID: id2, Month: 12, Day: 8, DayKey: "12-08"}); !errors.Is(err, store.ErrSubmissionNotPending) {
		t.Fatalf("UpdatePendingSubmission on rejected expected ErrSubmissionNotPending, got %v", err)
	}

	// Re-submitting the rejected (day_key, sha256) now succeeds because partial index only guards pending.
	reSub := sampleSubmission("u2", "sha-ccc", "12-08", "6_sha-ccc.png")
	id3, err := db.CreateSubmission(ctx, &reSub, 2, 2)
	if err != nil {
		t.Fatalf("re-submit after reject: %v", err)
	}
	if err := db.DeleteSubmission(ctx, id3); err != nil {
		t.Fatalf("DeleteSubmission: %v", err)
	}
	if deleted, err := db.GetSubmission(ctx, id3); err != nil || deleted != nil {
		t.Fatalf("expected nil after DeleteSubmission, got (%+v, %v)", deleted, err)
	}
}

func TestApproveSubmissionDoubleApproveRace(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	sub := sampleSubmission("u1", "sha-race", "04-09", "1_sha-race.jpg")
	sub.Month = 4
	sub.Day = 9
	sub.Title = "Steins;Gate"
	sub.SubmitterName = "kurisu"
	id, err := db.CreateSubmission(ctx, &sub, 50, 5)
	if err != nil {
		t.Fatalf("CreateSubmission: %v", err)
	}

	const workers = 6
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		successes   int
		notPending  int
		otherErrors []error
		entryID     int64
	)

	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			eid, pKey, err := db.ApproveSubmission(ctx, id, "04-April/09/sha-race.jpg")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				successes++
				entryID = eid
				if pKey != "1_sha-race.jpg" {
					otherErrors = append(otherErrors, errors.New("unexpected pending key: "+pKey))
				}
			case errors.Is(err, store.ErrSubmissionNotPending):
				notPending++
			default:
				otherErrors = append(otherErrors, err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if len(otherErrors) > 0 || successes != 1 || notPending != workers-1 {
		t.Fatalf("race results: successes=%d notPending=%d otherErrors=%v", successes, notPending, otherErrors)
	}

	entries, err := db.ListByDayKey(ctx, "04-09", 2026, true)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 approved entry, got len=%d err=%v", len(entries), err)
	}
	e := entries[0]
	if e.ID != entryID || e.SourcePostID != "sub:1" || e.Method != models.MethodCommunity || e.SourceAuthor != "kurisu" {
		t.Fatalf("unexpected live entry fields: %+v", e)
	}
}

func TestAniListCacheSchemaCompatibility(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if got, hit, err := db.GetAniListCache(ctx, "id:154587"); err != nil || hit || got != nil {
		t.Fatalf("expected cache miss, got (%+v, %v, %v)", got, hit, err)
	}

	want := models.AniListMedia{
		ID:           154587,
		Title:        "Frieren: Beyond Journey's End",
		MediaType:    models.MediaTypeAnime,
		SiteURL:      "https://anilist.co/anime/154587",
		Description:  "After a ten-year quest...",
		AverageScore: 91,
		Genres:       []string{"Adventure", "Drama", "Fantasy"},
		Episodes:     28,
		IsAdult:      false,
	}
	if err := db.PutAniListCache(ctx, "id:154587", want); err != nil {
		t.Fatalf("PutAniListCache: %v", err)
	}

	// Verify exact snake_case JSON keys stored in SQLite match aniday-backfill.
	var rawJSON string
	if err := db.SQL().QueryRow(`SELECT media_json FROM anilist_cache WHERE lookup_key = 'id:154587'`).Scan(&rawJSON); err != nil {
		t.Fatalf("select raw media_json: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &fields); err != nil {
		t.Fatalf("unmarshal raw media_json: %v", err)
	}
	for _, key := range []string{"id", "title", "media_type", "site_url", "description", "average_score", "genres", "episodes", "chapters", "is_adult"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing snake_case JSON key %q in %s", key, rawJSON)
		}
	}

	got, hit, err := db.GetAniListCache(ctx, "id:154587")
	if err != nil || !hit || got == nil || got.Title != want.Title || got.AverageScore != 91 {
		t.Fatalf("GetAniListCache = (%+v, %v, %v)", got, hit, err)
	}
}

func sampleSubmission(userID, sha, dayKey, pendingKey string) models.Submission {
	return models.Submission{
		Month:         12,
		Day:           8,
		DayKey:        dayKey,
		PendingKey:    pendingKey,
		SHA256:        sha,
		PHash:         "0123456789abcdef",
		Width:         1280,
		Height:        720,
		SubmitterID:   userID,
		SubmitterName: "tester-" + userID,
		SourceGuildID: "guild-1",
		Title:         "Sample Anime",
		MediaType:     models.MediaTypeAnime,
		Genres:        []string{"Comedy"},
	}
}

func cloneSub(s models.Submission) *models.Submission {
	cp := s
	cp.Genres = append([]string(nil), s.Genres...)
	return &cp
}

func TestSubmissionsDailyLimitAndSource(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()

	create := func(user, sha, day string) (int64, error) {
		sub := sampleSubmission(user, sha, "12-08", "p_"+sha+".png")
		sub.SubmitDay = day
		return db.CreateSubmission(ctx, &sub, 100, 5)
	}

	if has, err := db.HasSubmissionOnDay(ctx, "u1", "2026-12-08"); err != nil || has {
		t.Fatalf("HasSubmissionOnDay before insert = (%v, %v)", has, err)
	}

	// Rejected rows keep the day's slot.
	id, err := create("u1", "sha-1", "2026-12-08")
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := db.RejectSubmission(ctx, id); err != nil {
		t.Fatalf("RejectSubmission: %v", err)
	}
	if _, err := create("u1", "sha-2", "2026-12-08"); !errors.Is(err, store.ErrDailyLimit) {
		t.Fatalf("after reject err = %v, want ErrDailyLimit", err)
	}
	if has, err := db.HasSubmissionOnDay(ctx, "u1", "2026-12-08"); err != nil || !has {
		t.Fatalf("HasSubmissionOnDay after reject = (%v, %v)", has, err)
	}

	// Other days, other users and day-less rows are unaffected.
	for _, c := range []struct{ user, sha, day string }{
		{"u1", "sha-3", "2026-12-09"},
		{"u2", "sha-4", "2026-12-08"},
		{"u1", "sha-5", ""},
		{"u1", "sha-6", ""},
	} {
		if _, err := create(c.user, c.sha, c.day); err != nil {
			t.Fatalf("create %+v: %v", c, err)
		}
	}

	// Deleting the row (failed card post) frees the slot.
	id, err = create("u3", "sha-7", "2026-12-08")
	if err != nil {
		t.Fatalf("u3 create: %v", err)
	}
	if err := db.DeleteSubmission(ctx, id); err != nil {
		t.Fatalf("DeleteSubmission: %v", err)
	}
	if _, err := create("u3", "sha-8", "2026-12-08"); err != nil {
		t.Fatalf("create after delete: %v", err)
	}

	assertSourceRoundTrip(t, db)
}

// assertSourceRoundTrip checks an explicit source and the discord default
// survive GetSubmission and ListPendingByDayKey along with submit_day.
func assertSourceRoundTrip(t *testing.T, db *store.DB) {
	t.Helper()
	ctx := context.Background()

	web := sampleSubmission("w1", "sha-web", "03-01", "p_web.png")
	web.Source, web.SubmitDay = models.SubmissionSourceWeb, "2026-12-10"
	webID, err := db.CreateSubmission(ctx, &web, 100, 5)
	if err != nil {
		t.Fatalf("create web: %v", err)
	}
	discord := sampleSubmission("d1", "sha-discord", "03-01", "p_discord.png")
	discordID, err := db.CreateSubmission(ctx, &discord, 100, 5)
	if err != nil || discord.Source != models.SubmissionSourceDiscord {
		t.Fatalf("create discord: source=%q err=%v", discord.Source, err)
	}

	got, err := db.GetSubmission(ctx, webID)
	if err != nil || got.Source != models.SubmissionSourceWeb || got.SubmitDay != "2026-12-10" {
		t.Fatalf("web row = %+v, err=%v", got, err)
	}
	pending, err := db.ListPendingByDayKey(ctx, "03-01")
	if err != nil || len(pending) != 2 || pending[1].ID != discordID ||
		pending[1].Source != models.SubmissionSourceDiscord || pending[1].SubmitDay != "" {
		t.Fatalf("pending list = %+v, err=%v", pending, err)
	}
}

func TestCreateSubmissionConcurrentSameUserSameDay(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "race.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	const workers = 8
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		ok, limited int
		unexpected  []error
		start       = make(chan struct{})
	)
	for n := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub := sampleSubmission("racer", fmt.Sprintf("sha-%d", n), "12-08", fmt.Sprintf("p_%d.png", n))
			sub.SubmitDay = "2026-12-08"
			<-start
			_, err := db.CreateSubmission(context.Background(), &sub, 100, 50)

			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, store.ErrDailyLimit):
				limited++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if ok != 1 || limited != workers-1 || len(unexpected) > 0 {
		t.Fatalf("ok=%d limited=%d unexpected=%v", ok, limited, unexpected)
	}
}

// TestMigrateSubmissionsTwice opens a database whose submissions table
// predates source and submit_day, twice, and checks the columns, defaults
// and partial unique index without disturbing the legacy row.
func TestMigrateSubmissionsTwice(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy-subs.db")
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	_, err = raw.Exec(`
	CREATE TABLE submissions (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		status TEXT NOT NULL DEFAULT 'pending',
		month INTEGER NOT NULL, day INTEGER NOT NULL, day_key TEXT NOT NULL,
		pending_key TEXT NOT NULL DEFAULT '', sha256 TEXT NOT NULL, phash TEXT NOT NULL,
		width INTEGER NOT NULL, height INTEGER NOT NULL, is_nsfw INTEGER NOT NULL DEFAULT 0,
		submitter_id TEXT NOT NULL, submitter_name TEXT NOT NULL DEFAULT '',
		source_guild_id TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '',
		media_type TEXT NOT NULL DEFAULT 'UNKNOWN', anilist_id INTEGER NOT NULL DEFAULT 0,
		anilist_url TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
		score TEXT NOT NULL DEFAULT '', genres_json TEXT NOT NULL DEFAULT '[]',
		episodes INTEGER NOT NULL DEFAULT 0, chapters INTEGER NOT NULL DEFAULT 0,
		review_channel_id TEXT NOT NULL DEFAULT '', review_message_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL
	);
	INSERT INTO submissions (month, day, day_key, sha256, phash, width, height, submitter_id, created_at, updated_at)
	VALUES (12, 8, '12-08', 'legacy-sha', '0123456789abcdef', 1, 1, 'old-user', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
	`)
	if closeErr := raw.Close(); err != nil || closeErr != nil {
		t.Fatalf("seed legacy submissions: %v / %v", err, closeErr)
	}

	for pass := 1; pass <= 2; pass++ {
		db, err := store.Open(dbPath)
		if err != nil {
			t.Fatalf("pass %d: store.Open: %v", pass, err)
		}

		legacy, err := db.GetSubmission(context.Background(), 1)
		if err != nil || legacy == nil || legacy.Source != models.SubmissionSourceDiscord || legacy.SubmitDay != "" {
			t.Fatalf("pass %d: legacy row = %+v, err=%v", pass, legacy, err)
		}

		var indexes int
		err = db.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_submissions_user_day'`).Scan(&indexes)
		if err != nil || indexes != 1 {
			t.Fatalf("pass %d: idx_submissions_user_day count=%d err=%v", pass, indexes, err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("pass %d: close: %v", pass, err)
		}
	}
}

// TestDeleteOrphanedPending keeps rows that have a review card, are not
// pending, or are newer than the cutoff, and deletes only old card-less
// pending rows, returning their pending keys.
func TestDeleteOrphanedPending(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()

	ids := map[string]int64{}
	for _, name := range []string{"orphan", "fresh", "carded", "rejected"} {
		sub := sampleSubmission("u-"+name, "sha-"+name, "12-08", name+".png")
		if ids[name], err = db.CreateSubmission(ctx, &sub, 10, 5); err != nil {
			t.Fatalf("CreateSubmission %s: %v", name, err)
		}
	}
	old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	for _, name := range []string{"orphan", "carded", "rejected"} {
		if _, err := db.SQL().Exec(`UPDATE submissions SET created_at = ? WHERE id = ?`, old, ids[name]); err != nil {
			t.Fatalf("age %s: %v", name, err)
		}
	}
	if err := db.SetSubmissionReviewMessage(ctx, ids["carded"], "rev", "msg"); err != nil {
		t.Fatalf("SetSubmissionReviewMessage: %v", err)
	}
	if _, err := db.RejectSubmission(ctx, ids["rejected"]); err != nil {
		t.Fatalf("RejectSubmission: %v", err)
	}

	keys, err := db.DeleteOrphanedPending(ctx, time.Now().Add(-10*time.Minute))
	if err != nil || len(keys) != 1 || keys[0] != "orphan.png" {
		t.Fatalf("DeleteOrphanedPending = %v, %v; want [orphan.png]", keys, err)
	}
	for name, id := range ids {
		got, err := db.GetSubmission(ctx, id)
		if err != nil || (got == nil) != (name == "orphan") {
			t.Fatalf("%s: row present = %v, err %v", name, got != nil, err)
		}
	}
}
