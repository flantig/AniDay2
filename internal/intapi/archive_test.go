package intapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

func TestInternalGETRequiresSecret(t *testing.T) {
	ah := newAPIHarness(t)
	paths := []string{
		DaysPath, DaysPath + "/12-08", ImagesPath + "/1",
		SearchPath + "?q=frieren", CoverPath + "/1", EntriesPath + "/1/cover",
	}
	for _, p := range paths {
		for _, secret := range []string{"", "wrong-secret"} {
			if resp := ah.get(t, p, secret); resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("GET %s secret=%q status = %d, want 401", p, secret, resp.StatusCode)
			}
		}
	}
	if ids, _, searches := ah.al.calls(); len(ids) != 0 || searches != 0 {
		t.Fatalf("unauthorized requests reached AniList: ids=%v searches=%d", ids, searches)
	}

	// An unset server secret fails closed even when the header is present.
	open := httptest.NewServer(NewServer(Config{Logger: log.New(io.Discard, "", 0)}).Handler)
	defer open.Close()
	req, _ := http.NewRequest(http.MethodGet, open.URL+DaysPath, nil)
	req.Header.Set(submitapi.HeaderInternalSecret, "anything")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("empty server secret status = %d, want 401", resp.StatusCode)
	}
}

func TestArchiveDaysAndEntries(t *testing.T) {
	ah := newAPIHarness(t)
	friday := 5
	glitchID := ah.seedEntry(t, models.Entry{Month: 3, Day: 8, DayKey: "03-08", SHA256: "g", IsNSFW: true,
		Title: "M\u0337e\u0338tamorphosis", MediaType: "MANGA", AniListID: 5,
		AniListURL: "https://anilist.co/manga/5", Score: "80%", Variant: "glitch"})
	ah.seedEntry(t, models.Entry{Month: 12, Day: 8, DayKey: "12-08", SHA256: "m", Title: "Berserk",
		MediaType: "MANGA", AniListID: 30002, AniListURL: "https://anilist.co/manga/30002",
		Genres: []string{"Action", "Drama", "Fantasy", "Horror"}, Score: "92%", Chapters: 380})
	gameID := ah.seedEntry(t, models.Entry{Month: 12, Day: 8, DayKey: "12-08", SHA256: "ga", Title: "Hollow Knight",
		MediaType: "GAME", AniListURL: "https://www.metacritic.com/game/hollow-knight/", Genres: []string{"Metroidvania"}})
	ah.seedEntry(t, models.Entry{Month: 12, Day: 8, DayKey: "12-08", SHA256: "o", Title: "Avatar",
		MediaType: "OTHER", AniListURL: "https://www.imdb.com/title/tt0417299/"})
	ah.seedEntry(t, models.Entry{Month: 0, Day: 13, DayKey: "02-13", Weekday: &friday, SHA256: "f",
		Title: "Friday the 13th", MediaType: "OTHER"})
	if err := os.MkdirAll(ah.coverDir, 0o755); err != nil {
		t.Fatalf("mkdir covers: %v", err)
	}
	for _, cid := range []int64{gameID, glitchID} {
		if err := os.WriteFile(filepath.Join(ah.coverDir, fmt.Sprintf("entry-%d.img", cid)), testPNG(t), 0o644); err != nil {
			t.Fatalf("write entry cover %d: %v", cid, err)
		}
	}

	var days submitapi.DaysResponse
	decodeJSON(t, ah.get(t, DaysPath, string(testSecret)), &days)
	if want := []string{"02-13", "03-08", "03-13", "11-13", "12-08"}; days.Year != 2026 || !slices.Equal(days.Days, want) {
		t.Fatalf("days = %+v, want 2026 %v", days, want)
	}
	for _, bad := range []string{DaysPath + "?year=1969", DaysPath + "?year=x", DaysPath + "/13-01"} {
		if resp := ah.get(t, bad, string(testSecret)); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", bad, resp.StatusCode)
		}
	}

	var dec submitapi.DayEntriesResponse
	resp := ah.get(t, DaysPath+"/12-08?year=2026", string(testSecret))
	raw, _ := io.ReadAll(resp.Body)
	for _, leak := range []string{"reddit_user", "post-", "submitter", "source"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("day payload leaks %q: %s", leak, raw)
		}
	}
	if err := json.Unmarshal(raw, &dec); err != nil {
		t.Fatalf("decode day: %v", err)
	}
	byType := map[string]submitapi.EntryItem{}
	for _, it := range dec.Entries {
		byType[it.MediaType] = it
	}
	manga, game, other := byType["MANGA"], byType["GAME"], byType["OTHER"]
	wantInfo := [][2]string{{"Genre", "Action, Drama, Fantasy"}, {"Rating", "92%"}, {"Chapters", "380"}}
	if len(dec.Entries) != 3 || !slices.Equal(manga.Info, wantInfo) || !manga.HasCover ||
		manga.AniListID != 30002 || manga.LinkLabel != "AniList" || manga.HasEntryCover {
		t.Fatalf("manga item = %+v (entries %d)", manga, len(dec.Entries))
	}
	if game.Info[0] != [2]string{"Type", "Game"} || game.HasCover || !game.HasEntryCover ||
		game.LinkLabel != "Metacritic" || game.AniList != "https://www.metacritic.com/game/hollow-knight/" {
		t.Fatalf("game item = %+v", game)
	}
	if other.Info[0] != [2]string{"Type", "Other"} || other.HasCover || other.HasEntryCover ||
		other.LinkLabel != "IMDb" || other.AniList != "https://www.imdb.com/title/tt0417299/" {
		t.Fatalf("other item = %+v", other)
	}

	var glitchDay submitapi.DayEntriesResponse
	decodeJSON(t, ah.get(t, DaysPath+"/03-08?year=2026", string(testSecret)), &glitchDay)
	glitch := glitchDay.Entries[0]
	wantGlitch := [][2]string{{"Genre", "???"}, {"Rating", "???"}, {"Chapters", "???"}}
	if glitch.Synopsis != "???" || !slices.Equal(glitch.Info, wantGlitch) ||
		glitch.AniListID != 0 || glitch.AniList != "" || glitch.LinkLabel != "" ||
		glitch.HasCover || glitch.HasEntryCover {
		t.Fatalf("glitch item = %+v", glitch)
	}
	if glitch.Name != "Metamorphosis" || glitch.Title == glitch.Name || !glitch.NSFW {
		t.Fatalf("glitch name/title = %q / %q nsfw=%v", glitch.Name, glitch.Title, glitch.NSFW)
	}

	var friDay submitapi.DayEntriesResponse
	decodeJSON(t, ah.get(t, DaysPath+"/11-13?year=2026", string(testSecret)), &friDay)
	if len(friDay.Entries) != 1 || friDay.Entries[0].Title != "Friday the 13th" {
		t.Fatalf("recurring 11-13 entries = %+v", friDay.Entries)
	}
}
