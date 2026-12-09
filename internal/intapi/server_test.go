package intapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
	"github.com/flantig/AniDay2/submitapi"
)

const oldUser = "175928847299117063" // April 2016 snowflake, passes the age rule

var testSecret = []byte("0123456789abcdef0123456789abcdef")

type apiHarness struct {
	srv   *httptest.Server
	db    *store.DB
	cards []*discordgo.MessageSend
}

// newAPIHarness serves NewServer's handler over httptest with an in-memory
// store and a ReviewPoster that records cards instead of calling Discord.
func newAPIHarness(t *testing.T) *apiHarness {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ah := &apiHarness{db: db}
	h := &commands.Handler{
		DB:              db,
		Blobs:           store.NewLocalStore(t.TempDir(), ""),
		ReviewChannelID: "rev-ch",
		Now:             func() time.Time { return time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC) },
		Logger:          log.New(io.Discard, "", 0),
		ReviewPoster: func(_ string, m *discordgo.MessageSend) (*discordgo.Message, error) {
			ah.cards = append(ah.cards, m)
			return &discordgo.Message{ID: "card-1"}, nil
		},
	}

	ah.srv = httptest.NewServer(NewServer("", testSecret, h, log.New(io.Discard, "", 0)).Handler)
	t.Cleanup(ah.srv.Close)
	return ah
}

// part is one multipart field; raw parts let tests send malformed meta.
type part struct {
	name string
	data []byte
}

func metaPart(t *testing.T, m submitapi.Meta) part {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	return part{"meta", raw}
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// post signs the multipart body of parts with secret at ts and POSTs it.
func (ah *apiHarness) post(t *testing.T, secret []byte, ts time.Time, parts ...part) *http.Response {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, p := range parts {
		w, err := mw.CreateFormFile(p.name, p.name)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		_, _ = w.Write(p.data)
	}
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ah.srv.URL+SubmitPath, bytes.NewReader(body.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set(submitapi.HeaderTimestamp, strconv.FormatInt(ts.Unix(), 10))
	req.Header.Set(submitapi.HeaderSignature, submitapi.Sign(secret, ts.Unix(), body.Bytes()))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

func validMeta() submitapi.Meta {
	return submitapi.Meta{SubmitterID: oldUser, SubmitterName: "Web User", DayKey: "12-08", Title: "Frieren", MediaType: "ANIME"}
}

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

func TestSubmitTransportErrors(t *testing.T) {
	img := testPNG(t)
	now := time.Now()
	cases := []struct {
		name   string
		secret []byte
		ts     time.Time
		parts  func(t *testing.T) []part
		want   int
	}{
		{"wrong secret", []byte("another-secret-another-secret-xx"), now, nil, http.StatusUnauthorized},
		{"stale timestamp", testSecret, now.Add(-10 * time.Minute), nil, http.StatusUnauthorized},
		{"bad meta json", testSecret, now, func(*testing.T) []part { return []part{{"meta", []byte("{nope")}, {"image", img}} }, http.StatusBadRequest},
		{"missing image", testSecret, now, func(t *testing.T) []part { return []part{metaPart(t, validMeta())} }, http.StatusBadRequest},
		{"non-numeric submitter", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.SubmitterID = "abc"
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"non-canonical submitter", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.SubmitterID = "0" + oldUser
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"meta over 4 KiB", testSecret, now, func(t *testing.T) []part {
			m := validMeta()
			m.Title = strings.Repeat("x", submitapi.MaxMetaBytes)
			return []part{metaPart(t, m), {"image", img}}
		}, http.StatusBadRequest},
		{"oversize image", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), {"image", make([]byte, submitapi.MaxImageBytes+1)}}
		}, http.StatusRequestEntityTooLarge},
		{"oversize body", testSecret, now, func(t *testing.T) []part {
			return []part{metaPart(t, validMeta()), {"image", make([]byte, maxBodyBytes)}}
		}, http.StatusRequestEntityTooLarge},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ah := newAPIHarness(t)
			parts := []part{metaPart(t, validMeta()), {"image", img}}
			if tc.parts != nil {
				parts = tc.parts(t)
			}
			if resp := ah.post(t, tc.secret, tc.ts, parts...); resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
			if len(ah.cards) != 0 {
				t.Fatalf("rejected request posted a review card")
			}
		})
	}
}

func TestSubmitRejectsWrongMethod(t *testing.T) {
	ah := newAPIHarness(t)
	resp, err := http.Get(ah.srv.URL + SubmitPath)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", resp.StatusCode)
	}
}

// TestShutdownWaitCoversSubmit ties the graceful wait to the request read
// timeout plus the longest SubmitImage run, so shutdown never cuts one off.
func TestShutdownWaitCoversSubmit(t *testing.T) {
	srv := NewServer("", testSecret, &commands.Handler{}, log.New(io.Discard, "", 0))
	if want := srv.ReadTimeout + commands.MaxSubmitDuration; shutdownTimeout < want {
		t.Fatalf("shutdownTimeout %v < read %v + submit %v", shutdownTimeout, srv.ReadTimeout, commands.MaxSubmitDuration)
	}
}

// TestServeDrainsInFlightRequest cancels Serve while a handler is running and
// checks the request still completes and Serve then returns cleanly.
func TestServeDrainsInFlightRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	entered := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})}

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, srv, ln) }()

	got := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			got <- err.Error()
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		got <- string(body)
	}()

	<-entered
	cancel()
	if body := <-got; body != "done" {
		t.Fatalf("in-flight request got %q, want done", body)
	}
	if err := <-served; err != nil {
		t.Fatalf("Serve = %v, want nil", err)
	}
}
