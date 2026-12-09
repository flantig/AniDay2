package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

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
