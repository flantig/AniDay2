package intapi

import (
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/store"
	"github.com/flantig/AniDay2/submitapi"
)

const oldUser = "175928847299117063" // April 2016 snowflake, passes the age rule

var (
	testSecret = []byte("0123456789abcdef0123456789abcdef")
	testNow    = time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
)

type apiHarness struct {
	srv      *httptest.Server
	db       *store.DB
	seed     *sql.DB
	blobs    *store.LocalStore
	al       *fakeAniList
	cover    *coverTransport
	coverDir string
	mu       sync.Mutex
	cards    []*discordgo.MessageSend
}

// newAPIHarness serves NewServer's handler over httptest with a temp-file
// store (plus a raw seed connection for entries), a fake AniList client, a
// fake cover CDN transport, and a ReviewPoster that records cards.
func newAPIHarness(t *testing.T) *apiHarness {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "aniday.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seed, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open seed conn: %v", err)
	}
	t.Cleanup(func() { _ = seed.Close() })

	ah := &apiHarness{
		db:       db,
		seed:     seed,
		blobs:    store.NewLocalStore(filepath.Join(dir, "blobs"), ""),
		al:       newFakeAniList(),
		cover:    &coverTransport{body: testPNG(t)},
		coverDir: filepath.Join(dir, "covers"),
	}
	quiet := log.New(io.Discard, "", 0)
	h := &commands.Handler{
		DB:              db,
		Blobs:           ah.blobs,
		AniList:         ah.al,
		ReviewChannelID: "rev-ch",
		Now:             func() time.Time { return testNow },
		Logger:          quiet,
		ReviewPoster: func(_ string, m *discordgo.MessageSend) (*discordgo.Message, error) {
			ah.mu.Lock()
			defer ah.mu.Unlock()
			ah.cards = append(ah.cards, m)
			return &discordgo.Message{ID: "card-1"}, nil
		},
	}

	ah.srv = httptest.NewServer(NewServer(Config{
		Secret: testSecret, Submitter: h, Store: db, Blobs: ah.blobs, AniList: ah.al,
		CoverDir: ah.coverDir, CoverTransport: ah.cover, Now: func() time.Time { return testNow }, Logger: quiet,
	}).Handler)
	t.Cleanup(ah.srv.Close)
	return ah
}

// get issues a GET with the internal secret header (omitted when secret is
// empty) plus optional extra header pairs, closing the body at cleanup.
func (ah *apiHarness) get(t *testing.T, path, secret string, kv ...string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, ah.srv.URL+path, nil)
	if secret != "" {
		req.Header.Set(submitapi.HeaderInternalSecret, secret)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		req.Header.Set(kv[i], kv[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// decodeJSON decodes resp's body into v, failing the test on a non-200 status.
func decodeJSON(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}
