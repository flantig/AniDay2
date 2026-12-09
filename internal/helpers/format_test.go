package helpers_test

import (
	"context"
	"strings"
	"testing"

	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
)

func TestLinkLabel(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://anilist.co/anime/154587", "AniList"},
		{"https://www.anilist.co/manga/30002", "AniList"},
		{"https://www.metacritic.com/game/hollow-knight/", "Metacritic"},
		{"https://metacritic.com/game/hades/", "Metacritic"},
		{"https://www.igdb.com/games/hades", "IGDB"},
		{"https://www.imdb.com/title/tt0417299/", "IMDb"},
		{"https://hololive.hololivepro.com/en/talents/gawr-gura/", "hololive"},
		{"https://hololivepro.com/en/", "hololive"},
		{"https://en.wikipedia.org/wiki/Avatar", "Wikipedia"},
		{"https://wikipedia.org/wiki/Test", "Wikipedia"},
		{"https://example.com/item", "Source"},
		{"://bad-url", "Source"},
		{"", "Source"},
	}

	for _, tc := range cases {
		if got := helpers.LinkLabel(tc.raw); got != tc.want {
			t.Errorf("LinkLabel(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestFormatLinksForNonAniListEntries(t *testing.T) {
	blobs := &stubBlobStore{data: map[string][]byte{"12-08/pic.png": []byte("img")}}

	cases := []struct {
		name      string
		mediaType string
		url       string
		wantSub   string
		wantNone  bool
	}{
		{
			name:      "game metacritic",
			mediaType: models.MediaTypeGame,
			url:       "https://www.metacritic.com/game/hollow-knight/",
			wantSub:   "[Metacritic](https://www.metacritic.com/game/hollow-knight/)",
		},
		{
			name:      "other imdb",
			mediaType: models.MediaTypeOther,
			url:       "https://www.imdb.com/title/tt0417299/",
			wantSub:   "[IMDb](https://www.imdb.com/title/tt0417299/)",
		},
		{
			name:      "other hololive",
			mediaType: models.MediaTypeOther,
			url:       "https://hololive.hololivepro.com/en/talents/gawr-gura/",
			wantSub:   "[hololive](https://hololive.hololivepro.com/en/talents/gawr-gura/)",
		},
		{
			name:      "non-https ignored",
			mediaType: models.MediaTypeGame,
			url:       "http://www.igdb.com/games/hades",
			wantNone:  true,
		},
		{
			name:      "empty url ignored",
			mediaType: models.MediaTypeOther,
			url:       "",
			wantNone:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			entry := models.Entry{
				DayKey:     "12-08",
				StorageKey: "12-08/pic.png",
				Title:      "Test Entry",
				MediaType:  tc.mediaType,
				AniListURL: tc.url,
			}
			payload, err := helpers.BuildEntryPayload(context.Background(), blobs, entry, 0, 1, true)
			if err != nil {
				t.Fatalf("BuildEntryPayload: %v", err)
			}
			info := payload.Embed.Fields[len(payload.Embed.Fields)-1].Value
			if tc.wantNone {
				if strings.Contains(info, "](") {
					t.Fatalf("expected no link in info, got %q", info)
				}
				return
			}
			if !strings.Contains(info, tc.wantSub) {
				t.Fatalf("info %q missing %q", info, tc.wantSub)
			}
		})
	}
}
