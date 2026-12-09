package intapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/flantig/AniDay2/internal/models"
)

// fakeAniList satisfies both commands.AniListClient and SearchClient, serving
// canned media by ID and recording every lookup so tests can assert which
// AniList paths a request did (or did not) touch.
type fakeAniList struct {
	mu          sync.Mutex
	byID        map[int]models.AniListMedia
	search      []models.AniListMedia
	idCalls     []int
	titleCalls  int
	searchCalls int
}

func newFakeAniList() *fakeAniList {
	return &fakeAniList{byID: map[int]models.AniListMedia{}}
}

func (f *fakeAniList) LookupByID(_ context.Context, id int) (*models.AniListMedia, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.idCalls = append(f.idCalls, id)
	if m, ok := f.byID[id]; ok {
		return &m, nil
	}
	return nil, nil
}

func (f *fakeAniList) LookupByTitle(context.Context, string, string) (*models.AniListMedia, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.titleCalls++
	return nil, nil
}

func (f *fakeAniList) SearchPage(context.Context, string) ([]models.AniListMedia, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searchCalls++
	return f.search, nil
}

// calls snapshots the recorded lookups under the lock.
func (f *fakeAniList) calls() (ids []int, titles, searches int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.idCalls...), f.titleCalls, f.searchCalls
}

// coverTransport stands in for the AniList image CDN: every request gets body
// with 200 and is counted, so tests can prove a cover came from disk or cache.
type coverTransport struct {
	body []byte
	hits atomic.Int32
}

func (c *coverTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.hits.Add(1)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"image/png"}},
		Body:       io.NopCloser(bytes.NewReader(c.body)),
	}, nil
}

// seedEntry inserts e through the raw seed connection (store has no public
// entry writer outside approval) and returns its row ID. A nil e.Weekday seeds
// a fixed-date entry; otherwise a weekday recurrence with e.Month (0 = any).
func (ah *apiHarness) seedEntry(t *testing.T, e models.Entry) int64 {
	t.Helper()
	genres, _ := json.Marshal(e.Genres)
	res, err := ah.seed.Exec(
		`INSERT INTO entries (
			month, day, day_key, weekday, storage_key, sha256, phash, width, height,
			is_nsfw, source_post_id, source_author, title, media_type, anilist_id,
			anilist_url, description, score, genres_json, episodes, chapters, variant, created_at
		) VALUES (?, ?, ?, ?, ?, ?, '0123456789abcdef', 800, 600, ?, ?, 'reddit_user', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Month, e.Day, e.DayKey, e.Weekday, e.StorageKey, e.SHA256,
		e.IsNSFW, "post-"+e.SHA256, e.Title, e.MediaType, e.AniListID,
		e.AniListURL, e.Description, e.Score, string(genres), e.Episodes, e.Chapters, e.Variant,
		"2026-01-01T00:00:00Z",
	)
	if err != nil {
		t.Fatalf("seed entry %q: %v", e.Title, err)
	}
	id, _ := res.LastInsertId()
	return id
}
