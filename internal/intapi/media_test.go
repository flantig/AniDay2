package intapi

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

func TestEntryImageServesAndRevalidates(t *testing.T) {
	ah := newAPIHarness(t)
	img := testPNG(t)
	if _, err := ah.blobs.Put(t.Context(), "entries/12-08/abc.png", img); err != nil {
		t.Fatalf("put blob: %v", err)
	}
	id := ah.seedEntry(t, models.Entry{Month: 12, Day: 8, DayKey: "12-08", StorageKey: "entries/12-08/abc.png",
		SHA256: "abc123", Title: "Frieren", MediaType: "ANIME"})
	path := ImagesPath + "/" + strconv.FormatInt(id, 10)

	resp := ah.get(t, path, string(testSecret))
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, img) {
		t.Fatalf("image status = %d, %d bytes", resp.StatusCode, len(body))
	}
	if resp.Header.Get("Content-Type") != "image/png" || resp.Header.Get("ETag") != `"abc123"` ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("image headers = %v", resp.Header)
	}

	if resp := ah.get(t, path, string(testSecret), "If-None-Match", `"abc123"`); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidate status = %d, want 304", resp.StatusCode)
	}
	if resp := ah.get(t, ImagesPath+"/999", string(testSecret)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing id status = %d, want 404", resp.StatusCode)
	}
	if resp := ah.get(t, ImagesPath+"/-1", string(testSecret)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("negative id status = %d, want 400", resp.StatusCode)
	}
}

func TestAniListSearchClampsShortQueries(t *testing.T) {
	ah := newAPIHarness(t)
	ah.al.search = []models.AniListMedia{{ID: 154587, Title: "Frieren", MediaType: "ANIME",
		Episodes: 28, CoverURL: "https://s4.anilist.co/f.png"}}

	var res submitapi.SearchResponse
	decodeJSON(t, ah.get(t, SearchPath+"?q=%20f%20", string(testSecret)), &res)
	if res.Items == nil || len(res.Items) != 0 {
		t.Fatalf("short query items = %#v, want empty non-nil", res.Items)
	}
	decodeJSON(t, ah.get(t, SearchPath+"?q=frieren", string(testSecret)), &res)
	if len(res.Items) != 1 || res.Items[0].AniListID != 154587 || !res.Items[0].HasCover {
		t.Fatalf("search items = %+v", res.Items)
	}
	if _, _, searches := ah.al.calls(); searches != 1 {
		t.Fatalf("SearchPage calls = %d, want 1 (short query must skip AniList)", searches)
	}
}

func TestAniListCoverGuardsAndCaches(t *testing.T) {
	ah := newAPIHarness(t)
	put := func(id int, url string) {
		key := "id:" + strconv.Itoa(id)
		if err := ah.db.PutAniListCache(t.Context(), key, models.AniListMedia{ID: id, CoverURL: url}); err != nil {
			t.Fatalf("put cache: %v", err)
		}
	}
	put(777, "https://s4.anilist.co/file/cover777.png")
	put(666, "https://evil.example/cover.png")

	// Unreferenced, uncached IDs never reach AniList or the CDN.
	for _, p := range []string{CoverPath + "/999", CoverPath + "/666"} {
		if resp := ah.get(t, p, string(testSecret)); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", p, resp.StatusCode)
		}
	}
	if ids, _, _ := ah.al.calls(); len(ids) != 0 || ah.cover.hits.Load() != 0 {
		t.Fatalf("anti-DoS breached: lookups=%v cdn hits=%d", ids, ah.cover.hits.Load())
	}

	resp := ah.get(t, CoverPath+"/777", string(testSecret))
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("cached cover status = %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if _, err := os.Stat(filepath.Join(ah.coverDir, "777.img")); err != nil {
		t.Fatalf("cover not written to disk: %v", err)
	}
	etag := resp.Header.Get("ETag")
	if resp := ah.get(t, CoverPath+"/777", string(testSecret), "If-None-Match", etag); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidate status = %d, want 304", resp.StatusCode)
	}

	// A cover for an ID that an entry references is resolved via LookupByID.
	ah.seedEntry(t, models.Entry{Month: 1, Day: 1, DayKey: "01-01", SHA256: "e", Title: "Mushishi",
		MediaType: "ANIME", AniListID: 457})
	ah.al.byID[457] = models.AniListMedia{ID: 457, CoverURL: "https://s4.anilist.co/file/cover457.png"}
	if resp := ah.get(t, CoverPath+"/457", string(testSecret)); resp.StatusCode != http.StatusOK {
		t.Fatalf("referenced cover status = %d, want 200", resp.StatusCode)
	}
	if ids, _, _ := ah.al.calls(); len(ids) != 1 || ids[0] != 457 || ah.cover.hits.Load() != 2 {
		t.Fatalf("lookups=%v cdn hits=%d, want [457] and 2", ids, ah.cover.hits.Load())
	}
}

func TestEntryCoverServesLocalOnly(t *testing.T) {
	ah := newAPIHarness(t)
	img := testPNG(t)
	if err := os.MkdirAll(ah.coverDir, 0o755); err != nil {
		t.Fatalf("mkdir covers: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ah.coverDir, "entry-42.img"), img, 0o644); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	path := EntriesPath + "/42/cover"
	if resp := ah.get(t, path, "wrong"); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d, want 401", resp.StatusCode)
	}
	resp := ah.get(t, path, string(testSecret))
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, img) ||
		resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("Cache-Control") != "public, max-age=604800" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("entry cover status=%d len=%d headers=%v", resp.StatusCode, len(body), resp.Header)
	}
	if resp := ah.get(t, path, string(testSecret), "If-None-Match", resp.Header.Get("ETag")); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidate status = %d, want 304", resp.StatusCode)
	}
	if resp := ah.get(t, EntriesPath+"/99/cover", string(testSecret)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing cover status = %d, want 404", resp.StatusCode)
	}
	if resp := ah.get(t, EntriesPath+"/0/cover", string(testSecret)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid id status = %d, want 400", resp.StatusCode)
	}
	if ids, _, _ := ah.al.calls(); len(ids) != 0 || ah.cover.hits.Load() != 0 {
		t.Fatalf("local entry cover triggered remote fetch: lookups=%v cdn=%d", ids, ah.cover.hits.Load())
	}
}
