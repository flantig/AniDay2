package anilist_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/store"
)

const searchPageJSON = `{"data": {"Page": {"media": [
	{"id": 154587, "type": "ANIME", "siteUrl": "https://anilist.co/anime/154587", "episodes": 28,
	 "coverImage": {"large": "https://s4.anilist.co/file/frieren.png"}, "title": {"userPreferred": "Frieren"}},
	{"id": 118586, "type": "MANGA", "siteUrl": "https://anilist.co/manga/118586", "chapters": 140,
	 "coverImage": {"large": "https://s4.anilist.co/file/frieren-manga.png"}, "title": {"userPreferred": "Frieren (Manga)"}},
	{"id": 1, "type": "NOVEL", "title": {"userPreferred": "Filtered"}}
]}}}`

// TestSearchPageFiltersAndWarmsCaches checks that SearchPage keeps only
// ANIME/MANGA, sends the ranked Page query, caches the slice under a
// case-insensitive key, and seeds anilist_cache so LookupByID needs no request.
func TestSearchPageFiltersAndWarmsCaches(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	var requests atomic.Int32
	var gotBody atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		gotBody.Store(string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, searchPageJSON)
	}))
	defer srv.Close()

	client := anilist.NewClient(db, anilist.Config{Endpoint: srv.URL, NoPacing: true})
	items, err := client.SearchPage(t.Context(), "Frieren")
	if err != nil {
		t.Fatalf("SearchPage: %v", err)
	}
	if len(items) != 2 || items[0].CoverURL != "https://s4.anilist.co/file/frieren.png" || items[1].MediaType != "MANGA" {
		t.Fatalf("items = %+v", items)
	}
	if body, _ := gotBody.Load().(string); !strings.Contains(body, "SEARCH_MATCH") || !strings.Contains(body, "coverImage") {
		t.Fatalf("query body = %s", body)
	}

	again, err := client.SearchPage(t.Context(), "  FRIEREN ")
	if err != nil || len(again) != 2 {
		t.Fatalf("cached SearchPage = %+v (err %v)", again, err)
	}
	media, err := client.LookupByID(t.Context(), 118586)
	if err != nil || media == nil || media.CoverURL != "https://s4.anilist.co/file/frieren-manga.png" {
		t.Fatalf("LookupByID from cache = %+v (err %v)", media, err)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("AniList requests = %d, want 1", n)
	}
}
