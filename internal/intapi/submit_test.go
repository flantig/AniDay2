package intapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

func TestSubmitHappyPathStoresWebSource(t *testing.T) {
	ah := newAPIHarness(t)
	resp := ah.post(t, testSecret, time.Now(), metaPart(t, validMeta()), part{"image", testPNG(t)})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	var res submitapi.Result
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if res.Status != submitapi.StatusOK || res.SubmissionID != 1 || res.DayLabel != "December 08" {
		t.Fatalf("result = %+v", res)
	}

	sub, err := ah.db.GetSubmission(t.Context(), 1)
	if err != nil || sub == nil || sub.Source != models.SubmissionSourceWeb || sub.SubmitterID != oldUser || sub.SourceGuildID != "" {
		t.Fatalf("stored submission = %+v (err %v)", sub, err)
	}
	if len(ah.cards) != 1 || !strings.Contains(ah.cards[0].Embeds[0].Fields[0].Value, "**Source:** pelicanhouse.cc") {
		t.Fatalf("review card missing web Source line: %d cards", len(ah.cards))
	}
}

func TestSubmitBusinessRejectionIsStill200(t *testing.T) {
	ah := newAPIHarness(t)
	meta := validMeta()
	meta.DayKey = "02-30"

	resp := ah.post(t, testSecret, time.Now(), metaPart(t, meta), part{"image", testPNG(t)})
	var res submitapi.Result
	_ = json.NewDecoder(resp.Body).Decode(&res)
	if resp.StatusCode != http.StatusOK || res.Status != submitapi.StatusInvalidDate || res.Message == "" {
		t.Fatalf("status %d result %+v", resp.StatusCode, res)
	}
}

func TestSubmitTruncatesNameAndTitle(t *testing.T) {
	ah := newAPIHarness(t)
	meta := validMeta()
	meta.SubmitterName = strings.Repeat("名", 150)
	meta.Title = strings.Repeat("t", 300)

	if resp := ah.post(t, testSecret, time.Now(), metaPart(t, meta), part{"image", testPNG(t)}); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	sub, _ := ah.db.GetSubmission(t.Context(), 1)
	if sub == nil ||
		utf8.RuneCountInString(sub.SubmitterName) > submitapi.MaxNameRunes ||
		utf8.RuneCountInString(sub.Title) > submitapi.MaxTitleRunes ||
		!utf8.ValidString(sub.SubmitterName) {
		t.Fatalf("not truncated: %+v", sub)
	}
}

// TestSubmitPinsAniListIDUnlessGameOrOther checks that a web-picked AniList ID
// is resolved by LookupByID (never title search) for ANIME, while GAME and
// OTHER submissions drop the ID and skip AniList entirely.
func TestSubmitPinsAniListIDUnlessGameOrOther(t *testing.T) {
	cases := []struct {
		mediaType string
		wantID    int
		wantCalls int
	}{
		{"ANIME", 154587, 1},
		{"GAME", 0, 0},
		{"OTHER", 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.mediaType, func(t *testing.T) {
			ah := newAPIHarness(t)
			ah.al.byID[154587] = models.AniListMedia{ID: 154587, Title: "Sousou no Frieren", MediaType: "ANIME",
				SiteURL: "https://anilist.co/anime/154587"}
			meta := validMeta()
			meta.MediaType, meta.AniListID = tc.mediaType, 154587
			if resp := ah.post(t, testSecret, time.Now(), metaPart(t, meta), part{"image", testPNG(t)}); resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}

			sub, err := ah.db.GetSubmission(t.Context(), 1)
			if err != nil || sub == nil || sub.AniListID != tc.wantID || sub.MediaType != tc.mediaType {
				t.Fatalf("stored submission = %+v (err %v)", sub, err)
			}
			ids, titles, _ := ah.al.calls()
			if len(ids) != tc.wantCalls || titles != 0 {
				t.Fatalf("LookupByID calls = %v, title lookups = %d", ids, titles)
			}
		})
	}
}
