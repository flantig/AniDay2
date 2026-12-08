package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

type recordedDiscordReq struct {
	Method      string
	Path        string
	ContentType string
	Body        []byte
}

// mockDiscordTransport records every Discord REST request and answers 200 with a
// canned message body. fail maps a URL path suffix to an HTTP status that is
// returned instead, with a Discord-style JSON error body.
type mockDiscordTransport struct {
	mu       sync.Mutex
	requests []recordedDiscordReq
	guilds   map[string]string
	fail     map[string]int
}

func (m *mockDiscordTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}

	m.mu.Lock()
	m.requests = append(m.requests, recordedDiscordReq{
		Method:      req.Method,
		Path:        req.URL.Path,
		ContentType: req.Header.Get("Content-Type"),
		Body:        body,
	})
	m.mu.Unlock()

	for suffix, status := range m.fail {
		if strings.HasSuffix(req.URL.Path, suffix) {
			return jsonResponse(req, status, `{"message":"Missing Access","code":50001}`), nil
		}
	}

	respBody := `{"id":"msg-1","channel_id":"rev-ch"}`
	if req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/guilds/") {
		parts := strings.Split(strings.TrimSuffix(req.URL.Path, "/"), "/")
		guildID := parts[len(parts)-1]
		ownerID := m.guilds[guildID]
		if ownerID == "" {
			ownerID = "owner-fallback"
		}
		respBody = fmt.Sprintf(`{"id":%q,"owner_id":%q}`, guildID, ownerID)
	}

	return jsonResponse(req, http.StatusOK, respBody), nil
}

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

func (m *mockDiscordTransport) snapshot() []recordedDiscordReq {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedDiscordReq, len(m.requests))
	copy(out, m.requests)
	return out
}

func newMockDiscordSession(t *testing.T, tr *mockDiscordTransport) *discordgo.Session {
	t.Helper()
	s, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	s.Client = &http.Client{Transport: tr}
	s.StateEnabled = true
	return s
}

type stubAniListClient struct {
	byID       map[int]*models.AniListMedia
	byTitle    map[string]*models.AniListMedia
	idCalls    int
	titleCalls int
}

func (c *stubAniListClient) LookupByID(_ context.Context, id int) (*models.AniListMedia, error) {
	c.idCalls++
	return c.byID[id], nil
}

func (c *stubAniListClient) LookupByTitle(_ context.Context, title, _ string) (*models.AniListMedia, error) {
	c.titleCalls++
	return c.byTitle[strings.ToLower(strings.TrimSpace(title))], nil
}

func TestEditPayloadR2FailoverAndClearAttachments(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	guard := store.NewR2Guard(db, store.R2Limits{MaxClassBOps: 1})
	localDir := t.TempDir()
	blobs := store.NewLocalStore(localDir, "https://cdn.example.com")
	blobs.SetR2Guard(guard, log.New(io.Discard, "", 0))

	entry := models.Entry{
		DayKey:     "12-08",
		StorageKey: "12-December/08/abcdef012345.png",
		Title:      "Failover Entry",
	}
	if _, err := blobs.Put(ctx, entry.StorageKey, []byte("local-png-bytes")); err != nil {
		t.Fatalf("blobs.Put: %v", err)
	}
	// Exhaust the 1-op Class B quota so the next BuildEntryPayload fails over locally.
	if err := guard.ReserveRead(ctx, 1); err != nil {
		t.Fatalf("guard.ReserveRead: %v", err)
	}
	if !blobs.UsesPublicURL() {
		t.Fatalf("expected UsesPublicURL() == true")
	}

	failoverPayload, err := helpers.BuildEntryPayload(ctx, blobs, entry, 0, 1, false)
	if err != nil {
		t.Fatalf("BuildEntryPayload failover: %v", err)
	}
	if failoverPayload.File == nil {
		t.Fatalf("expected local failover File even when UsesPublicURL() == true")
	}

	tr := &mockDiscordTransport{}
	s := newMockDiscordSession(t, tr)
	h := &Handler{Logger: log.New(io.Discard, "", 0)}
	inter := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:    "int-1",
			AppID: "app-1",
			Token: "tok-1",
		},
	}

	// Case 1: Failover attachment upload + replaceAttachments=true clears prior attachments.
	h.editPayload(s, inter, failoverPayload, true)

	reqs := tr.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 discord request, got %d", len(reqs))
	}
	payloadJSON, fileName, fileData := parseMultipartWebhookEdit(t, reqs[0])
	if fileName != "abcdef012345.png" || string(fileData) != "local-png-bytes" {
		t.Fatalf("unexpected uploaded failover file (%q, %q)", fileName, string(fileData))
	}
	if !strings.Contains(string(payloadJSON), `"attachments":[]`) {
		t.Fatalf("expected explicit empty attachments array in multipart payload_json: %s", payloadJSON)
	}

	// Case 2: R2 recovery (File == nil) + replaceAttachments=true still sends attachments:[].
	r2Payload := helpers.EntryPayload{
		Embed: &discordgo.MessageEmbed{
			Title: "December 08",
			Image: &discordgo.MessageEmbedImage{URL: "https://cdn.example.com/12-December/08/abcdef012345.png"},
		},
	}
	h.editPayload(s, inter, r2Payload, true)

	reqs = tr.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 discord requests, got %d", len(reqs))
	}
	if !strings.Contains(reqs[1].ContentType, "application/json") {
		t.Fatalf("expected JSON request when File==nil, got %q", reqs[1].ContentType)
	}
	if !strings.Contains(string(reqs[1].Body), `"attachments":[]`) {
		t.Fatalf("expected explicit attachments:[] when replaceAttachments=true: %s", reqs[1].Body)
	}

	// Case 3: replaceAttachments=false omits attachments clearing while still uploading File.
	freshFailover, err := helpers.BuildEntryPayload(ctx, blobs, entry, 0, 1, false)
	if err != nil {
		t.Fatalf("second BuildEntryPayload failover: %v", err)
	}
	h.editPayload(s, inter, freshFailover, false)

	reqs = tr.snapshot()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 discord requests, got %d", len(reqs))
	}
	payloadJSON3, fileName3, _ := parseMultipartWebhookEdit(t, reqs[2])
	if fileName3 != "abcdef012345.png" {
		t.Fatalf("expected failover file upload with replaceAttachments=false, got %q", fileName3)
	}
	if strings.Contains(string(payloadJSON3), `"attachments"`) {
		t.Fatalf("did not expect attachments key when replaceAttachments=false: %s", payloadJSON3)
	}
}

func TestRateLimiterSlidingWindowAndMemoryBound(t *testing.T) {
	now := time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(3, time.Hour)
	rl.SetClock(func() time.Time { return now })

	for i := range 3 {
		allowed, retry := rl.Allow("u1")
		if !allowed || retry != 0 {
			t.Fatalf("call %d expected (true, 0), got (%v, %v)", i+1, allowed, retry)
		}
	}

	// Advance 10m: 4th call blocked with 50m retryAfter; second user remains unaffected.
	now = now.Add(10 * time.Minute)
	if allowed, retry := rl.Allow("u1"); allowed || retry != 50*time.Minute {
		t.Fatalf("4th call expected (false, 50m), got (%v, %v)", allowed, retry)
	}
	if allowed, retry := rl.Allow("u2"); !allowed || retry != 0 {
		t.Fatalf("independent user u2 expected (true, 0), got (%v, %v)", allowed, retry)
	}

	// Advance past 1h window from original 3 calls: quota resets.
	now = now.Add(51 * time.Minute)
	if allowed, retry := rl.Allow("u1"); !allowed || retry != 0 {
		t.Fatalf("after window expected (true, 0), got (%v, %v)", allowed, retry)
	}

	// Memory bound: expired buckets are swept and active Sybil floods stay <= maxUsers.
	bounded := NewRateLimiter(2, time.Hour)
	bounded.SetClock(func() time.Time { return now })
	bounded.SetMaxUsers(5)

	for i := range 5 {
		if ok, _ := bounded.Allow(fmt.Sprintf("stale-%d", i)); !ok {
			t.Fatalf("expected initial allow for stale-%d", i)
		}
	}
	if bounded.Len() != 5 {
		t.Fatalf("expected 5 tracked buckets, got %d", bounded.Len())
	}

	now = now.Add(61 * time.Minute)
	if ok, _ := bounded.Allow("fresh"); !ok {
		t.Fatalf("expected fresh allow after window")
	}
	if bounded.Len() != 1 {
		t.Fatalf("expected expired buckets pruned to Len()==1, got %d", bounded.Len())
	}

	for i := range 25 {
		bounded.Allow(fmt.Sprintf("sybil-%d", i))
		if bounded.Len() > 5 {
			t.Fatalf("rate limiter exceeded maxUsers=5 during flood: Len()=%d", bounded.Len())
		}
	}
}

func TestModalInteractionUnmarshalExtractClampAndAniListRequery(t *testing.T) {
	// 1. Real Discord Interaction.UnmarshalJSON produces pointer ActionsRow/TextInput.
	rawModal := []byte(`{
		"id": "int-modal-1",
		"application_id": "app-1",
		"type": 5,
		"token": "tok-modal",
		"guild_id": "g1",
		"channel_id": "rev-ch",
		"member": {
			"permissions": "8",
			"user": {"id": "mod-1", "username": "mod"}
		},
		"data": {
			"custom_id": "submodal:details:1",
			"components": [
				{"type": 1, "components": [{"type": 4, "custom_id": "date", "value": "12-09"}]},
				{"type": 1, "components": [{"type": 4, "custom_id": "title", "value": "Frieren"}]},
				{"type": 1, "components": [{"type": 4, "custom_id": "anilist_id", "value": "154587"}]},
				{"type": 1, "components": [{"type": 4, "custom_id": "media_type", "value": "ANIME"}]},
				{"type": 1, "components": [{"type": 4, "custom_id": "nsfw", "value": "yes"}]}
			]
		}
	}`)

	var ic discordgo.InteractionCreate
	if err := json.Unmarshal(rawModal, &ic); err != nil {
		t.Fatalf("json.Unmarshal modal interaction: %v", err)
	}
	if _, ok := ic.ModalSubmitData().Components[0].(*discordgo.ActionsRow); !ok {
		t.Fatalf("expected *discordgo.ActionsRow after UnmarshalJSON, got %T", ic.ModalSubmitData().Components[0])
	}
	firstRow := ic.ModalSubmitData().Components[0].(*discordgo.ActionsRow)
	if _, ok := firstRow.Components[0].(*discordgo.TextInput); !ok {
		t.Fatalf("expected *discordgo.TextInput after UnmarshalJSON, got %T", firstRow.Components[0])
	}

	vals := extractModalValues(ic.ModalSubmitData().Components)
	wantVals := map[string]string{
		"date":       "12-09",
		"title":      "Frieren",
		"anilist_id": "154587",
		"media_type": "ANIME",
		"nsfw":       "yes",
	}
	for k, want := range wantVals {
		if vals[k] != want {
			t.Fatalf("extractModalValues[%q] = %q, want %q", k, vals[k], want)
		}
	}

	// 2. buildSynopsisModal clamps >1000-rune descriptions cleanly to MaxLength=1000.
	oversized := strings.Repeat("漢", 1250)
	synModal := buildSynopsisModal(models.Submission{
		ID:          9,
		Description: oversized,
		MediaType:   models.MediaTypeAnime,
		Episodes:    12,
	})
	synVals := extractModalValues(synModal.Components)
	gotSyn := synVals["synopsis"]
	if !utf8.ValidString(gotSyn) || utf8.RuneCountInString(gotSyn) != modalMaxSynopsis || !strings.HasSuffix(gotSyn, "...") {
		t.Fatalf("synopsis prefill not clamped properly: valid=%v runes=%d", utf8.ValidString(gotSyn), utf8.RuneCountInString(gotSyn))
	}
	row0 := synModal.Components[0].(discordgo.ActionsRow)
	ti0 := row0.Components[0].(discordgo.TextInput)
	if ti0.MaxLength != modalMaxSynopsis {
		t.Fatalf("synopsis TextInput.MaxLength = %d, want %d", ti0.MaxLength, modalMaxSynopsis)
	}

	// 3. Conditional AniList re-query behavior via HandleModalSubmit.
	ctx := context.Background()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	sub := models.Submission{
		Month:           12,
		Day:             8,
		DayKey:          "12-08",
		PendingKey:      "abc_0123456789ab.png",
		SHA256:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PHash:           "0123456789abcdef",
		Width:           1280,
		Height:          720,
		IsNSFW:          false,
		SubmitterID:     "sub-u1",
		SubmitterName:   "alice",
		Title:           "Frieren",
		MediaType:       models.MediaTypeAnime,
		AniListID:       154587,
		AniListURL:      "https://anilist.co/anime/154587",
		Description:     "Curated manual synopsis",
		Score:           "91%",
		Genres:          []string{"Adventure", "Drama"},
		Episodes:        28,
		ReviewChannelID: "rev-ch",
		ReviewMessageID: "rev-msg",
	}
	subID, err := db.CreateSubmission(ctx, &sub, 50, 5)
	if err != nil || subID != 1 {
		t.Fatalf("CreateSubmission: id=%d err=%v", subID, err)
	}

	aniStub := &stubAniListClient{
		byTitle: map[string]*models.AniListMedia{
			"steins;gate": {
				ID:           9253,
				Title:        "Steins;Gate",
				MediaType:    models.MediaTypeAnime,
				SiteURL:      "https://anilist.co/anime/9253",
				Description:  "El Psy Kongroo",
				AverageScore: 90,
				Genres:       []string{"Sci-Fi", "Thriller"},
				Episodes:     24,
			},
		},
		byID: map[int]*models.AniListMedia{
			20583: {
				ID:           20583,
				Title:        "KonoSuba",
				MediaType:    models.MediaTypeAnime,
				SiteURL:      "https://anilist.co/anime/20583",
				Description:  "Kazuma gets isekai'd.",
				AverageScore: 81,
				Genres:       []string{"Adventure", "Comedy"},
				Episodes:     10,
			},
		},
	}

	tr := &mockDiscordTransport{}
	s := newMockDiscordSession(t, tr)
	h := &Handler{
		DB:              db,
		AniList:         aniStub,
		ReviewChannelID: "rev-ch",
		Now:             func() time.Time { return time.Date(2026, time.December, 8, 12, 0, 0, 0, time.UTC) },
		Logger:          log.New(io.Discard, "", 0),
	}

	// Date + NSFW-only change must preserve synopsis/genres and make zero AniList calls.
	h.HandleModalSubmit(s, &ic)
	if aniStub.idCalls != 0 || aniStub.titleCalls != 0 {
		t.Fatalf("date/NSFW-only edit queried AniList unexpectedly: id=%d title=%d", aniStub.idCalls, aniStub.titleCalls)
	}
	updated, err := db.GetSubmission(ctx, 1)
	if err != nil {
		t.Fatalf("GetSubmission after date/NSFW edit: %v", err)
	}
	if updated.DayKey != "12-09" || !updated.IsNSFW ||
		updated.Description != "Curated manual synopsis" ||
		!slices.Equal(updated.Genres, []string{"Adventure", "Drama"}) {
		t.Fatalf("date/NSFW edit did not preserve curated metadata: %+v", updated)
	}

	// Title change refreshes metadata via LookupByTitle.
	titleModal := buildDetailsModalSubmission(t, "12-09", "Steins;Gate", "154587", "ANIME", "no")
	h.HandleModalSubmit(s, titleModal)
	if aniStub.titleCalls != 1 || aniStub.idCalls != 0 {
		t.Fatalf("expected 1 title lookup and 0 ID lookups, got title=%d id=%d", aniStub.titleCalls, aniStub.idCalls)
	}
	updated, _ = db.GetSubmission(ctx, 1)
	if updated.AniListID != 9253 || updated.Description != "El Psy Kongroo" || updated.Score != "90%" {
		t.Fatalf("title change did not refresh AniList metadata: %+v", updated)
	}

	// AniList ID change refreshes metadata via LookupByID.
	idModal := buildDetailsModalSubmission(t, "12-09", "Steins;Gate", "20583", "ANIME", "no")
	h.HandleModalSubmit(s, idModal)
	if aniStub.idCalls != 1 || aniStub.titleCalls != 1 {
		t.Fatalf("expected 1 ID lookup after ID change, got id=%d title=%d", aniStub.idCalls, aniStub.titleCalls)
	}
	updated, _ = db.GetSubmission(ctx, 1)
	if updated.Title != "KonoSuba" || updated.AniListID != 20583 || updated.Episodes != 10 {
		t.Fatalf("ID change did not refresh AniList metadata: %+v", updated)
	}

	// Clearing AniList ID detaches ID/URL without calling AniList.
	clearModal := buildDetailsModalSubmission(t, "12-09", "KonoSuba", "", "ANIME", "no")
	h.HandleModalSubmit(s, clearModal)
	if aniStub.idCalls != 1 || aniStub.titleCalls != 1 {
		t.Fatalf("clearing AniList ID should not call AniList, got id=%d title=%d", aniStub.idCalls, aniStub.titleCalls)
	}
	updated, _ = db.GetSubmission(ctx, 1)
	if updated.AniListID != 0 || updated.AniListURL != "" {
		t.Fatalf("expected cleared AniList linkage, got id=%d url=%q", updated.AniListID, updated.AniListURL)
	}
}

func TestReviewerAuthAndDoubleApproveRaceSafety(t *testing.T) {
	ctx := context.Background()
	tr := &mockDiscordTransport{
		guilds: map[string]string{
			"g-owned": "guild-owner-1",
		},
	}
	s := newMockDiscordSession(t, tr)

	makeClick := func(channelID, guildID, userID string, perms int64, customID string) *discordgo.InteractionCreate {
		return &discordgo.InteractionCreate{
			Interaction: &discordgo.Interaction{
				ID:        "int-" + userID,
				AppID:     "app-1",
				Token:     "tok-" + userID,
				Type:      discordgo.InteractionMessageComponent,
				ChannelID: channelID,
				GuildID:   guildID,
				Member: &discordgo.Member{
					Permissions: perms,
					User:        &discordgo.User{ID: userID, Username: userID},
				},
				Data: discordgo.MessageComponentInteractionData{
					CustomID: customID,
				},
			},
		}
	}

	// Part A: isAuthorizedReviewer checks channel, owner, guild admin, guild owner, and rejects non-admins.
	noChannelHandler := &Handler{OwnerUserID: "bot-owner"}
	if noChannelHandler.isAuthorizedReviewer(s, makeClick("rev-ch", "g1", "bot-owner", discordgo.PermissionAdministrator, "sub:approve:1")) {
		t.Fatalf("expected false when ReviewChannelID is empty")
	}

	authHandler := &Handler{
		ReviewChannelID: "rev-ch",
		OwnerUserID:     "bot-owner",
		Logger:          log.New(io.Discard, "", 0),
	}
	if authHandler.isAuthorizedReviewer(s, makeClick("other-ch", "g1", "bot-owner", discordgo.PermissionAdministrator, "sub:approve:1")) {
		t.Fatalf("expected false outside ReviewChannelID")
	}
	if !authHandler.isAuthorizedReviewer(s, makeClick("rev-ch", "g1", "bot-owner", 0, "sub:approve:1")) {
		t.Fatalf("expected OwnerUserID to be authorized in ReviewChannelID")
	}
	if !authHandler.isAuthorizedReviewer(s, makeClick("rev-ch", "g1", "admin-1", discordgo.PermissionAdministrator, "sub:approve:1")) {
		t.Fatalf("expected guild Administrator to be authorized in ReviewChannelID")
	}
	if !authHandler.isAuthorizedReviewer(s, makeClick("rev-ch", "g-owned", "guild-owner-1", 0, "sub:approve:1")) {
		t.Fatalf("expected guild owner to be authorized in ReviewChannelID")
	}
	if authHandler.isAuthorizedReviewer(s, makeClick("rev-ch", "g1", "regular-1", discordgo.PermissionManageServer, "sub:approve:1")) {
		t.Fatalf("expected Manage Server non-admin to be rejected")
	}

	// Part B: Double-approve race safety + non-admin rejection in HandleReviewButton.
	tmpDir := t.TempDir()
	db, err := store.Open(filepath.Join(tmpDir, "aniday.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	blobs := store.NewLocalStore(tmpDir, "")
	sha := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pendingKey := "abcd1234_0123456789ab.png"
	if err := blobs.PutPending(ctx, pendingKey, []byte("staged-png")); err != nil {
		t.Fatalf("PutPending: %v", err)
	}

	sub := models.Submission{
		Month:           12,
		Day:             8,
		DayKey:          "12-08",
		PendingKey:      pendingKey,
		SHA256:          sha,
		PHash:           "0123456789abcdef",
		Width:           1280,
		Height:          720,
		SubmitterID:     "submitter-1",
		SubmitterName:   "alice",
		Title:           "Frieren",
		MediaType:       models.MediaTypeAnime,
		ReviewChannelID: "rev-ch",
		ReviewMessageID: "rev-msg-1",
	}
	subID, err := db.CreateSubmission(ctx, &sub, 50, 5)
	if err != nil {
		t.Fatalf("CreateSubmission: %v", err)
	}

	h := &Handler{
		DB:              db,
		Blobs:           blobs,
		ReviewChannelID: "rev-ch",
		OwnerUserID:     "bot-owner",
		Logger:          log.New(io.Discard, "", 0),
	}

	// Non-admin click gets ephemeral rejection and leaves submission pending.
	nonAdminClick := makeClick("rev-ch", "g1", "regular-1", discordgo.PermissionSendMessages, fmt.Sprintf("sub:approve:%d", subID))
	h.HandleReviewButton(s, nonAdminClick)

	reqs := tr.snapshot()
	last := reqs[len(reqs)-1]
	if !strings.Contains(string(last.Body), "You do not have permission to moderate submissions here.") {
		t.Fatalf("unexpected non-admin rejection payload: %s", last.Body)
	}

	// Concurrent double-approve race across 6 moderators.
	reqBeforeRace := len(tr.snapshot())
	const racers = 6
	var wg sync.WaitGroup
	start := make(chan struct{})

	for idx := range racers {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			click := makeClick(
				"rev-ch",
				"g1",
				fmt.Sprintf("admin-%d", n),
				discordgo.PermissionAdministrator,
				fmt.Sprintf("sub:approve:%d", subID),
			)
			h.HandleReviewButton(s, click)
		}(idx)
	}

	close(start)
	wg.Wait()

	entries, err := db.ListByDayKey(ctx, "12-08", true)
	if err != nil {
		t.Fatalf("ListByDayKey: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("double-approve race created %d entries, want exactly 1", len(entries))
	}

	exists, err := blobs.Exists(ctx, entries[0].StorageKey)
	if err != nil || !exists {
		t.Fatalf("expected live approved blob %q to exist after race (exists=%v err=%v)", entries[0].StorageKey, exists, err)
	}
	if _, err := blobs.ReadPending(ctx, pendingKey); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected staged pending file deleted after approval, got err=%v", err)
	}

	var approvedReplies, rejectedReplies int
	for _, r := range tr.snapshot()[reqBeforeRace:] {
		if r.Method != http.MethodPatch || !strings.Contains(r.Path, "/webhooks/") {
			continue
		}
		bodyStr := string(r.Body)
		switch {
		case strings.Contains(bodyStr, "Approved submission #"):
			approvedReplies++
		case strings.Contains(bodyStr, "This submission is no longer pending."),
			strings.Contains(bodyStr, "This submission was already decided."),
			strings.Contains(bodyStr, "Cannot approve: a matching image already exists in entries for "),
			strings.Contains(bodyStr, "Failed to read staged image file."):
			rejectedReplies++
		default:
			t.Errorf("unexpected approve race reply: %s", bodyStr)
		}
	}
	if approvedReplies != 1 || rejectedReplies != racers-1 {
		t.Fatalf("expected 1 approved and %d cleanly rejected replies, got approved=%d rejected=%d", racers-1, approvedReplies, rejectedReplies)
	}

	// Subsequent sequential approve click fails cleanly without touching entries.
	beforeFollowup := len(tr.snapshot())
	h.HandleReviewButton(s, makeClick("rev-ch", "g1", "bot-owner", 0, fmt.Sprintf("sub:approve:%d", subID)))
	followupReqs := tr.snapshot()[beforeFollowup:]
	foundNotPending := false
	for _, r := range followupReqs {
		if strings.Contains(string(r.Body), "This submission is no longer pending.") {
			foundNotPending = true
		}
	}
	if !foundNotPending {
		t.Fatalf("expected sequential post-approval click to receive 'no longer pending'")
	}
	entriesAfter, _ := db.ListByDayKey(ctx, "12-08", true)
	if len(entriesAfter) != 1 {
		t.Fatalf("expected 1 entry after post-approval click, got %d", len(entriesAfter))
	}
}

func buildDetailsModalSubmission(t *testing.T, date, title, aniListID, mediaType, nsfw string) *discordgo.InteractionCreate {
	t.Helper()

	raw, err := json.Marshal(map[string]any{
		"id":             "int-modal-sub",
		"application_id": "app-1",
		"type":           discordgo.InteractionModalSubmit,
		"token":          "tok-modal-sub",
		"guild_id":       "g1",
		"channel_id":     "rev-ch",
		"member": map[string]any{
			"permissions": "8",
			"user":        map[string]any{"id": "mod-1", "username": "mod"},
		},
		"data": map[string]any{
			"custom_id": "submodal:details:1",
			"components": []map[string]any{
				{"type": 1, "components": []map[string]any{{"type": 4, "custom_id": "date", "value": date}}},
				{"type": 1, "components": []map[string]any{{"type": 4, "custom_id": "title", "value": title}}},
				{"type": 1, "components": []map[string]any{{"type": 4, "custom_id": "anilist_id", "value": aniListID}}},
				{"type": 1, "components": []map[string]any{{"type": 4, "custom_id": "media_type", "value": mediaType}}},
				{"type": 1, "components": []map[string]any{{"type": 4, "custom_id": "nsfw", "value": nsfw}}},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal modal json: %v", err)
	}

	var ic discordgo.InteractionCreate
	if err := json.Unmarshal(raw, &ic); err != nil {
		t.Fatalf("unmarshal modal json: %v", err)
	}
	return &ic
}

func parseMultipartWebhookEdit(t *testing.T, req recordedDiscordReq) ([]byte, string, []byte) {
	t.Helper()

	mediaType, params, err := mime.ParseMediaType(req.ContentType)
	if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
		t.Fatalf("expected multipart Content-Type, got %q (err=%v)", req.ContentType, err)
	}

	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	var (
		payloadJSON []byte
		fileName    string
		fileBytes   []byte
	)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("multipart NextPart: %v", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read multipart part %q: %v", part.FormName(), err)
		}
		switch part.FormName() {
		case "payload_json":
			payloadJSON = data
		case "files[0]":
			fileName = part.FileName()
			fileBytes = data
		}
	}

	return payloadJSON, fileName, fileBytes
}
