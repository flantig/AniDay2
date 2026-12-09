package commands

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
	"github.com/flantig/AniDay2/submitapi"
)

const (
	charReviewPath = "/channels/rev-ch/messages"
	charAttURL     = "https://cdn.discordapp.com/attachments/1/2/art.png"
	// charUser is a real-format snowflake from April 2016, old enough to pass the
	// account-age rule (bare IDs like "u1" fail it closed).
	charUser = "175928847299117063"
)

// fakeCDN stands in for cdn.discordapp.com. It serves one canned body for every
// request and counts hits; contentLength, when > 0, overrides the advertised
// Content-Length so oversize downloads can be faked without an 8 MB body.
type fakeCDN struct {
	body          []byte
	contentLength int64
	hits          atomic.Int32
}

func (f *fakeCDN) RoundTrip(req *http.Request) (*http.Response, error) {
	f.hits.Add(1)
	length := int64(len(f.body))
	if f.contentLength > 0 {
		length = f.contentLength
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": []string{"image/png"}},
		ContentLength: length,
		Body:          io.NopCloser(bytes.NewReader(f.body)),
		Request:       req,
	}, nil
}

// useFakeCDN swaps http.DefaultTransport for cdn until the test ends. The
// download helper builds its client with a nil Transport, so this global swap
// is the only seam; tests using it must never call t.Parallel.
func useFakeCDN(t *testing.T, cdn *fakeCDN) {
	t.Helper()
	prev := http.DefaultTransport
	http.DefaultTransport = cdn
	t.Cleanup(func() { http.DefaultTransport = prev })
}

type submitHarness struct {
	h   *Handler
	db  *store.DB
	dir string
	tr  *mockDiscordTransport
	s   *discordgo.Session
}

// newSubmitHarness wires a Handler to an in-memory SQLite store, a LocalStore
// under t.TempDir and the recording Discord mock, with the clock pinned to
// 2026-12-08 UTC so the "12-08" date resolves to "December 08".
func newSubmitHarness(t *testing.T) *submitHarness {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	dir := t.TempDir()
	tr := &mockDiscordTransport{}
	h := &Handler{
		DB:              db,
		Blobs:           store.NewLocalStore(dir, ""),
		ReviewChannelID: "rev-ch",
		Now:             func() time.Time { return time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC) },
		Logger:          log.New(io.Discard, "", 0),
	}

	sh := &submitHarness{h: h, db: db, dir: dir, tr: tr, s: newMockDiscordSession(t, tr)}
	h.ReviewPoster = SessionReviewPoster(sh.s)
	h.ReviewDeleter = SessionReviewDeleter(sh.s)

	return sh
}

// submit runs handleSubmit for userID with an attachment advertising attSize
// bytes and returns the last text shown to the user.
func (sh *submitHarness) submit(t *testing.T, userID string, attSize int) string {
	t.Helper()
	sh.h.handleSubmit(sh.s, submitInteraction(userID, attSize))
	return lastUserText(t, sh.tr.snapshot())
}

func (sh *submitHarness) cardPosted() bool {
	for _, r := range sh.tr.snapshot() {
		if r.Method == http.MethodPost && strings.HasSuffix(r.Path, charReviewPath) {
			return true
		}
	}
	return false
}

func (sh *submitHarness) pendingFiles(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(sh.dir, "pending"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatalf("read pending dir: %v", err)
	}
	return len(files)
}

func (sh *submitHarness) seed(t *testing.T, userID, sha, dayKey, submitDay string) {
	t.Helper()
	sub := models.Submission{
		Month: 12, Day: 8, DayKey: dayKey,
		PendingKey: "seed_" + sha, SHA256: sha, PHash: "ffffffffffffffff",
		Width: 1, Height: 1, SubmitterID: userID, SubmitDay: submitDay,
	}
	if _, err := sh.db.CreateSubmission(context.Background(), &sub, 0, 0); err != nil {
		t.Fatalf("seed submission: %v", err)
	}
}

// submitInteraction builds a /submit slash-command interaction from guild g1
// for date "12-08" with title, media_type and nsfw options and one resolved
// attachment pointing at the fake CDN.
func submitInteraction(userID string, attSize int) *discordgo.InteractionCreate {
	opt := func(name string, typ discordgo.ApplicationCommandOptionType, v any) *discordgo.ApplicationCommandInteractionDataOption {
		return &discordgo.ApplicationCommandInteractionDataOption{Name: name, Type: typ, Value: v}
	}

	return &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		ID:      "int-" + userID,
		AppID:   "app-1",
		Token:   "tok-" + userID,
		Type:    discordgo.InteractionApplicationCommand,
		GuildID: "g1",
		Member:  &discordgo.Member{User: &discordgo.User{ID: userID, Username: "name-" + userID}},
		Data: discordgo.ApplicationCommandInteractionData{
			Name: "submit",
			Options: []*discordgo.ApplicationCommandInteractionDataOption{
				opt("date", discordgo.ApplicationCommandOptionString, "12-08"),
				opt("image", discordgo.ApplicationCommandOptionAttachment, "att-1"),
				opt("title", discordgo.ApplicationCommandOptionString, "Frieren"),
				opt("media_type", discordgo.ApplicationCommandOptionString, "ANIME"),
				opt("nsfw", discordgo.ApplicationCommandOptionBoolean, true),
			},
			Resolved: &discordgo.ApplicationCommandInteractionDataResolved{
				Attachments: map[string]*discordgo.MessageAttachment{
					"att-1": {ID: "att-1", URL: charAttURL, Size: attSize},
				},
			},
		},
	}}
}

// lastUserText scans recorded requests backwards for the newest user-visible
// text: a webhook PATCH (deferred edit) or a type-4 interaction callback
// (immediate reply). Deferral callbacks carry no content and are skipped.
func lastUserText(t *testing.T, reqs []recordedDiscordReq) string {
	t.Helper()
	for i := len(reqs) - 1; i >= 0; i-- {
		r := reqs[i]
		var body struct {
			Content string `json:"content"`
			Data    struct {
				Content string `json:"content"`
			} `json:"data"`
		}
		switch {
		case r.Method == http.MethodPatch && strings.Contains(r.Path, "/webhooks/"):
		case r.Method == http.MethodPost && strings.HasSuffix(r.Path, "/callback"):
		default:
			continue
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatalf("decode %s %s: %v", r.Method, r.Path, err)
		}
		if text := body.Content + body.Data.Content; text != "" {
			return text
		}
	}
	t.Fatalf("no user-visible text in %d requests", len(reqs))
	return ""
}

func charPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := range 24 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 10), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSubmitCharacterizeHappyPath(t *testing.T) {
	sh := newSubmitHarness(t)
	img := charPNG(t)
	useFakeCDN(t, &fakeCDN{body: img})

	got := sh.submit(t, charUser, len(img))
	want := "Thanks! Your submission (#1) for December 08 has been queued for moderator review."
	if got != want {
		t.Fatalf("reply = %q, want %q", got, want)
	}

	sub, err := sh.db.GetSubmission(context.Background(), 1)
	if err != nil || sub == nil {
		t.Fatalf("GetSubmission: sub=%v err=%v", sub, err)
	}
	sum := sha256.Sum256(img)
	if sub.Status != models.SubmissionStatusPending || sub.DayKey != "12-08" || sub.Month != 12 || sub.Day != 8 ||
		sub.SHA256 != hex.EncodeToString(sum[:]) || sub.Width != 32 || sub.Height != 24 ||
		sub.SubmitterID != charUser || sub.SubmitterName != "name-"+charUser || sub.SourceGuildID != "g1" ||
		sub.Title != "Frieren" || sub.MediaType != models.MediaTypeAnime || !sub.IsNSFW ||
		sub.ReviewChannelID != "rev-ch" || sub.ReviewMessageID != "msg-1" {
		t.Fatalf("unexpected stored submission: %+v", sub)
	}

	staged, err := sh.h.Blobs.ReadPending(context.Background(), sub.PendingKey)
	if err != nil || !bytes.Equal(staged, img) {
		t.Fatalf("staged bytes mismatch: len=%d err=%v", len(staged), err)
	}

	assertReviewCardFile(t, sh.tr.snapshot(), sub.PendingKey, img)
}

// assertReviewCardFile checks the single review-card POST carries the staged
// image as files[0], named after the pending key, with the raw bytes.
func assertReviewCardFile(t *testing.T, reqs []recordedDiscordReq, pendingKey string, img []byte) {
	t.Helper()
	var cards []recordedDiscordReq
	for _, r := range reqs {
		if r.Method == http.MethodPost && strings.HasSuffix(r.Path, charReviewPath) {
			cards = append(cards, r)
		}
	}
	if len(cards) != 1 {
		t.Fatalf("expected 1 review card post, got %d", len(cards))
	}

	payload, name, data := parseMultipartWebhookEdit(t, cards[0])
	if name != pendingKey || !bytes.Equal(data, img) {
		t.Fatalf("card file = (%q, %d bytes), want (%q, %d bytes)", name, len(data), pendingKey, len(img))
	}
	if !strings.Contains(string(payload), `"embeds"`) || !strings.Contains(string(payload), `"components"`) {
		t.Fatalf("card payload missing embeds or components: %s", payload)
	}
}

func TestSubmitCharacterizeRejections(t *testing.T) {
	img := charPNG(t)
	sum := sha256.Sum256(img)
	imgSHA := hex.EncodeToString(sum[:])
	tooLarge := "Image is too large (maximum allowed size is 8 MB)."

	cases := []struct {
		name      string
		body      []byte
		contentLn int64
		attSize   int
		user      string // defaults to charUser
		seed      func(t *testing.T, sh *submitHarness)
		fail      map[string]int
		want      string
		wantRows  int
		wantCDN   bool
		wantCard  bool
		wantFiles int
	}{
		{
			name:     "duplicate pending image for the day",
			body:     img,
			seed:     func(t *testing.T, sh *submitHarness) { sh.seed(t, "u2", imgSHA, "12-08", "") },
			want:     "Thanks for the submission! We really appreciate it, though this image already exists for December 08.",
			wantRows: 1, wantCDN: true, // only the seeded u2 row
		},
		{
			name: "global queue full",
			body: img,
			seed: func(t *testing.T, sh *submitHarness) {
				for n := range maxGlobalPending {
					sh.seed(t, fmt.Sprintf("other-%d", n), fmt.Sprintf("sha-%d", n), "01-01", "")
				}
			},
			want:     "The moderation queue is currently full (100 pending submissions). Please try again later.",
			wantRows: 0, wantCDN: true,
		},
		{
			name: "user pending limit",
			body: img,
			seed: func(t *testing.T, sh *submitHarness) {
				for n := range maxUserPending {
					sh.seed(t, charUser, fmt.Sprintf("sha-%d", n), "01-01", "")
				}
			},
			want:     "You already have 5 submissions awaiting review. Please wait for them to be reviewed first.",
			wantRows: 0, wantCDN: true,
		},
		{
			name:     "already submitted today skips the download",
			body:     img,
			seed:     func(t *testing.T, sh *submitHarness) { sh.seed(t, charUser, "sha-today", "01-01", "2026-12-08") },
			want:     submitMessage(submitapi.StatusDailyLimit, "", 0),
			wantRows: 0, wantCDN: false,
		},
		{
			name:     "too-new account skips the download",
			user:     snowflakeAt(time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)),
			body:     img,
			want:     submitMessage(submitapi.StatusAccountTooNew, "", 0),
			wantRows: 0, wantCDN: false,
		},
		{
			name:     "review card post fails",
			body:     img,
			fail:     map[string]int{charReviewPath: http.StatusForbidden},
			want:     "Failed to send your submission for review. Please try again.",
			wantRows: 0, wantCDN: true, wantCard: true,
		},
		{
			name:     "undecodable image",
			body:     []byte("\x89PNG\r\n\x1a\nnot really a png at all"),
			want:     "Could not decode image. Please upload a valid PNG, JPEG, GIF, or WebP file.",
			wantRows: 0, wantCDN: true,
		},
		{
			name:     "attachment size over limit",
			body:     img,
			attSize:  submitapi.MaxImageBytes + 1,
			want:     tooLarge,
			wantRows: 0, wantCDN: false,
		},
		{
			name:      "download content length over limit",
			body:      img,
			contentLn: submitapi.MaxImageBytes + 1,
			want:      tooLarge,
			wantRows:  0, wantCDN: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sh := newSubmitHarness(t)
			sh.tr.fail = tc.fail
			cdn := &fakeCDN{body: tc.body, contentLength: tc.contentLn}
			useFakeCDN(t, cdn)
			if tc.seed != nil {
				tc.seed(t, sh)
			}
			attSize := tc.attSize
			if attSize == 0 {
				attSize = len(tc.body)
			}

			user := cmp.Or(tc.user, charUser)
			if got := sh.submit(t, user, attSize); got != tc.want {
				t.Fatalf("reply = %q, want %q", got, tc.want)
			}
			assertNoNewSubmission(t, sh, tc.wantRows)
			if hit := cdn.hits.Load() > 0; hit != tc.wantCDN {
				t.Fatalf("CDN hit = %v, want %v", hit, tc.wantCDN)
			}
			if sh.cardPosted() != tc.wantCard {
				t.Fatalf("card posted = %v, want %v", sh.cardPosted(), tc.wantCard)
			}
			if n := sh.pendingFiles(t); n != tc.wantFiles {
				t.Fatalf("pending files = %d, want %d", n, tc.wantFiles)
			}
		})
	}
}

// assertNoNewSubmission checks that charUser owns no rows on 12-08 and the 12-08
// pending list holds exactly wantRows seeded rows, so a rejected or rolled
// back submission left nothing behind.
func assertNoNewSubmission(t *testing.T, sh *submitHarness, wantRows int) {
	t.Helper()
	pending, err := sh.db.ListPendingByDayKey(context.Background(), "12-08")
	if err != nil {
		t.Fatalf("ListPendingByDayKey: %v", err)
	}
	if len(pending) != wantRows {
		t.Fatalf("pending rows for 12-08 = %d, want %d", len(pending), wantRows)
	}
	for _, p := range pending {
		if p.SubmitterID == charUser {
			t.Fatalf("unexpected charUser row left behind: %+v", p)
		}
	}

	var total int
	if err := sh.db.SQL().QueryRow(`SELECT COUNT(*) FROM submissions WHERE submitter_id = ? AND day_key = '12-08'`, charUser).Scan(&total); err != nil {
		t.Fatalf("count charUser rows: %v", err)
	}
	if total != 0 {
		t.Fatalf("charUser has %d rows on 12-08 (any status), want 0", total)
	}
}
