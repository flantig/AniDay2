package anilist_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

func TestAniListLookupCacheHTMLAndIsAdult(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	var requests atomic.Int32
	var gotUA string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": {
				"Media": {
					"id": 9253,
					"type": "ANIME",
					"siteUrl": "https://anilist.co/anime/9253",
					"isAdult": true,
					"averageScore": 89,
					"genres": ["Sci-Fi", "Thriller"],
					"episodes": 24,
					"chapters": 0,
					"description": "<i>El Psy Kongroo</i><br><br>Time &amp; travel.<br><br><br>Done.",
					"title": {
						"userPreferred": "Steins;Gate",
						"english": "Steins;Gate",
						"romaji": "Steins;Gate"
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	client := anilist.NewClient(db, anilist.Config{
		Endpoint: srv.URL,
		NoPacing: true,
	})
	ctx := context.Background()

	media, err := client.LookupByTitle(ctx, "Steins;Gate", models.MediaTypeAnime)
	if err != nil || media == nil {
		t.Fatalf("LookupByTitle: media=%+v err=%v", media, err)
	}
	if !strings.Contains(gotUA, "AniDay2") {
		t.Fatalf("expected polite AniDay2 User-Agent, got %q", gotUA)
	}
	if media.ID != 9253 || !media.IsAdult || media.Episodes != 24 || media.AverageScore != 89 {
		t.Fatalf("unexpected media fields: %+v", media)
	}
	if strings.Contains(media.Description, "<i>") || strings.Contains(media.Description, "<br>") || !strings.Contains(media.Description, "Time & travel.") {
		t.Fatalf("unexpected cleaned description: %q", media.Description)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected 1 upstream request, got %d", requests.Load())
	}

	// Second LookupByTitle hits cache without touching server.
	cachedTitle, err := client.LookupByTitle(ctx, "  steins;gate ", "anime")
	if err != nil || cachedTitle == nil || cachedTitle.ID != 9253 {
		t.Fatalf("cached LookupByTitle: %+v err=%v", cachedTitle, err)
	}

	// LookupByID also hits cache populated by LookupByTitle!
	cachedID, err := client.LookupByID(ctx, 9253)
	if err != nil || cachedID == nil || cachedID.Title != "Steins;Gate" {
		t.Fatalf("cached LookupByID: %+v err=%v", cachedID, err)
	}
	if requests.Load() != 1 {
		t.Fatalf("expected cache hits to keep request count at 1, got %d", requests.Load())
	}
}

func TestAniListRetryOn429AndNotFound(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if n == 2 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := anilist.NewClient(nil, anilist.Config{
		Endpoint:    srv.URL,
		NoPacing:    true,
		MaxRetries:  2,
		BaseBackoff: 5 * time.Millisecond,
	})

	media, err := client.LookupByID(context.Background(), 999999)
	if err != nil || media != nil {
		t.Fatalf("expected (nil, nil) after 429 retry -> 404, got (%+v, %v)", media, err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts.Load())
	}
}
