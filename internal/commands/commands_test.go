package commands_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/events"
	"github.com/flantig/AniDay2/internal/store"
)

type memoryBlobStore struct {
	publicBaseURL string
}

func (m *memoryBlobStore) Read(_ context.Context, _ string) ([]byte, error) {
	return []byte("img"), nil
}

func (m *memoryBlobStore) Put(_ context.Context, _ string, _ []byte) (bool, error) {
	return true, nil
}

func (m *memoryBlobStore) Delete(_ context.Context, _ string) error {
	return nil
}

func (m *memoryBlobStore) Exists(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func (m *memoryBlobStore) PutPending(_ context.Context, _ string, _ []byte) error {
	return nil
}

func (m *memoryBlobStore) ReadPending(_ context.Context, _ string) ([]byte, error) {
	return []byte("img"), nil
}

func (m *memoryBlobStore) DeletePending(_ context.Context, _ string) error {
	return nil
}

func (m *memoryBlobStore) PublicURL(key string) string {
	return m.publicBaseURL + "/" + key
}

func (m *memoryBlobStore) TryPublicURL(_ context.Context, key string) (string, error) {
	if m.publicBaseURL == "" {
		return "", nil
	}
	return m.PublicURL(key), nil
}

func (m *memoryBlobStore) UsesPublicURL() bool {
	return m.publicBaseURL != ""
}

func TestPermissionGuards(t *testing.T) {
	dm := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{},
	}
	if commands.HasAutoPermission(dm) || commands.HasNSFWPermission(dm, "owner-1") {
		t.Fatalf("DM interactions must never pass guild admin permission guards")
	}

	member := func(perms int64, userID string) *discordgo.InteractionCreate {
		return &discordgo.InteractionCreate{
			Interaction: &discordgo.Interaction{
				GuildID: "guild-1",
				Member: &discordgo.Member{
					Permissions: perms,
					User:        &discordgo.User{ID: userID},
				},
			},
		}
	}

	regular := member(discordgo.PermissionSendMessages, "u1")
	if commands.HasAutoPermission(regular) {
		t.Fatalf("regular user should not pass /auto guard")
	}
	if commands.HasNSFWPermission(regular, "owner-1") {
		t.Fatalf("regular user should not pass /nsfw guard")
	}

	manager := member(discordgo.PermissionManageServer, "u2")
	if !commands.HasAutoPermission(manager) {
		t.Fatalf("Manage Server user should pass /auto guard")
	}
	if commands.HasNSFWPermission(manager, "owner-1") {
		t.Fatalf("Manage Server user should not pass /nsfw guard")
	}

	admin := member(discordgo.PermissionAdministrator, "u3")
	if !commands.HasAutoPermission(admin) || !commands.HasNSFWPermission(admin, "") {
		t.Fatalf("Administrator should pass both /auto and /nsfw guards")
	}

	owner := member(0, "owner-1")
	if !commands.HasNSFWPermission(owner, "owner-1") {
		t.Fatalf("guild owner fallback should pass /nsfw guard")
	}
}

func TestDualGateNSFWLogic(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	channels := map[string]*discordgo.Channel{
		"sfw-ch":      {ID: "sfw-ch", Type: discordgo.ChannelTypeGuildText, NSFW: false},
		"nsfw-ch":     {ID: "nsfw-ch", Type: discordgo.ChannelTypeGuildText, NSFW: true},
		"nsfw-thread": {ID: "nsfw-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "nsfw-ch", NSFW: false},
		"sfw-thread":  {ID: "sfw-thread", Type: discordgo.ChannelTypeGuildPublicThread, ParentID: "sfw-ch", NSFW: false},
	}

	fetch := func(id string) (*discordgo.Channel, error) {
		ch, ok := channels[id]
		if !ok {
			return nil, errors.New("not found")
		}
		return ch, nil
	}

	h := &commands.Handler{DB: db}
	ctx := context.Background()

	// Guild has NSFW disabled by default: even NSFW channel must return false.
	if h.IsNSFWAllowed(ctx, fetch, "g1", "nsfw-ch") {
		t.Fatalf("expected false when guild NSFW is not enabled")
	}

	// Enable NSFW for guild g1.
	if err := db.SetNSFWEnabled(ctx, "g1", true); err != nil {
		t.Fatalf("SetNSFWEnabled: %v", err)
	}

	if h.IsNSFWAllowed(ctx, fetch, "g1", "sfw-ch") {
		t.Fatalf("expected false in non-NSFW channel even when guild NSFW is enabled")
	}
	if !h.IsNSFWAllowed(ctx, fetch, "g1", "nsfw-ch") {
		t.Fatalf("expected true in NSFW channel when guild NSFW is enabled")
	}
	if !h.IsNSFWAllowed(ctx, fetch, "g1", "nsfw-thread") {
		t.Fatalf("expected true in thread whose parent channel is NSFW")
	}
	if h.IsNSFWAllowed(ctx, fetch, "g1", "sfw-thread") {
		t.Fatalf("expected false in thread whose parent channel is SFW")
	}
	if h.IsNSFWAllowed(ctx, fetch, "", "nsfw-ch") {
		t.Fatalf("expected false in DM (empty guildID)")
	}
}

func TestSchedulerDuplicatePostPreventionAndFaultIsolation(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	now := time.Date(2026, time.December, 8, 6, 15, 0, 0, time.UTC)

	seedEntry(t, db, "12-08", "sha-sfw", "SFW Title", false)
	seedEntry(t, db, "12-08", "sha-nsfw", "NSFW Title", true)

	if err := db.SetAutoChannel(ctx, "g-ok", "ch-ok", 6); err != nil {
		t.Fatalf("SetAutoChannel g-ok: %v", err)
	}
	if err := db.SetAutoChannel(ctx, "g-fail", "ch-fail", 6); err != nil {
		t.Fatalf("SetAutoChannel g-fail: %v", err)
	}
	if err := db.SetAutoChannel(ctx, "g-later", "ch-later", 12); err != nil {
		t.Fatalf("SetAutoChannel g-later: %v", err)
	}

	sent := make(map[string]int)
	sched := &events.Scheduler{
		DB:       db,
		Blobs:    &memoryBlobStore{publicBaseURL: "https://cdn.example.com"},
		Location: time.UTC,
		FetchChannel: func(channelID string) (*discordgo.Channel, error) {
			return &discordgo.Channel{ID: channelID, NSFW: false}, nil
		},
		SendMessage: func(channelID string, _ *discordgo.MessageSend) error {
			if channelID == "ch-fail" {
				return errors.New("403 missing permissions")
			}
			sent[channelID]++
			return nil
		},
		Now:    func() time.Time { return now },
		Logger: log.New(io.Discard, "", 0),
	}

	// First tick: posts to ch-ok, logs error on ch-fail without aborting, skips ch-later.
	sched.Tick(ctx)
	if sent["ch-ok"] != 1 {
		t.Fatalf("expected 1 send to ch-ok, got %d", sent["ch-ok"])
	}
	if sent["ch-later"] != 0 {
		t.Fatalf("expected 0 sends to ch-later, got %d", sent["ch-later"])
	}

	// Second tick during the same UTC day must NOT duplicate post to ch-ok.
	sched.Tick(ctx)
	if sent["ch-ok"] != 1 {
		t.Fatalf("duplicate post occurred for ch-ok: count=%d", sent["ch-ok"])
	}

	// Failed guild was NOT marked posted so it can retry once fixed.
	failSub, err := db.GetSubscription(ctx, "g-fail")
	if err != nil {
		t.Fatalf("GetSubscription g-fail: %v", err)
	}
	if failSub.LastPostedDate != "" {
		t.Fatalf("failed guild should not be marked posted, got %q", failSub.LastPostedDate)
	}

	// Next UTC day at hour 6 posts again.
	now = now.AddDate(0, 0, 1)
	seedEntry(t, db, "12-09", "sha-next", "Dec 9 Title", false)
	sched.Tick(ctx)
	if sent["ch-ok"] != 2 {
		t.Fatalf("expected 2nd send on next UTC day, got %d", sent["ch-ok"])
	}
}

func seedEntry(t *testing.T, db *store.DB, dayKey, sha, title string, nsfw bool) {
	t.Helper()

	nsfwInt := 0
	if nsfw {
		nsfwInt = 1
	}

	_, err := db.SQL().Exec(
		`INSERT INTO entries (
			month, day, day_key, storage_key, sha256, phash, width, height,
			is_nsfw, source_post_id, title, media_type, genres_json, created_at
		) VALUES (12, 8, ?, ?, ?, '0', 800, 600, ?, 'p1', ?, 'ANIME', '["Comedy"]', ?)`,
		dayKey,
		dayKey+"/"+sha+".png",
		sha,
		nsfwInt,
		title,
		time.Now().UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		t.Fatalf("seedEntry: %v", err)
	}
}

func TestSchedulerEasternTimeDelayDSTAndDuplicateGuard(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation America/New_York: %v", err)
	}

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	seedEntry(t, db, "12-09", "sha-est", "EST Entry", false)
	seedEntry(t, db, "07-09", "sha-edt", "EDT Entry", false)

	if err := db.SetAutoChannel(ctx, "g-est", "ch-est", 0); err != nil {
		t.Fatalf("SetAutoChannel g-est: %v", err)
	}

	now := time.Date(2026, time.December, 9, 0, 0, 5, 0, nyLoc)
	sent := make(map[string]int)
	sched := &events.Scheduler{
		DB:        db,
		Blobs:     &memoryBlobStore{publicBaseURL: "https://cdn.example.com"},
		Location:  nyLoc,
		PostDelay: 10 * time.Second,
		FetchChannel: func(channelID string) (*discordgo.Channel, error) {
			return &discordgo.Channel{ID: channelID, NSFW: false}, nil
		},
		SendMessage: func(channelID string, _ *discordgo.MessageSend) error {
			sent[channelID]++
			return nil
		},
		Now:    func() time.Time { return now },
		Logger: log.New(io.Discard, "", 0),
	}

	// Pre-delay at 00:00:05 EST must not post.
	sched.Tick(ctx)
	if sent["ch-est"] != 0 {
		t.Fatalf("expected 0 sends before 10s delay, got %d", sent["ch-est"])
	}

	// At 00:00:10 EST, posts Dec 9 entry.
	now = time.Date(2026, time.December, 9, 0, 0, 10, 0, nyLoc)
	sched.Tick(ctx)
	if sent["ch-est"] != 1 {
		t.Fatalf("expected 1 send at 00:00:10 EST, got %d", sent["ch-est"])
	}

	// Subsequent tick on 2026-12-09 EST must not duplicate.
	now = time.Date(2026, time.December, 9, 0, 1, 10, 0, nyLoc)
	sched.Tick(ctx)
	if sent["ch-est"] != 1 {
		t.Fatalf("duplicate post occurred on EST date: count=%d", sent["ch-est"])
	}

	// In EDT (UTC-4), 00:00:10 EDT posts July 9 entry.
	now = time.Date(2026, time.July, 9, 0, 0, 10, 0, nyLoc)
	sched.Tick(ctx)
	if sent["ch-est"] != 2 {
		t.Fatalf("expected 2nd send at 00:00:10 EDT, got %d", sent["ch-est"])
	}
}

type recordedCmdReq struct {
	Method string
	Path   string
	Body   string
}

type cmdRoundTripper struct {
	mu       sync.Mutex
	requests []recordedCmdReq
}

func (rt *cmdRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	if req.Body != nil {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = string(raw)
	}

	rt.mu.Lock()
	rt.requests = append(rt.requests, recordedCmdReq{
		Method: req.Method,
		Path:   req.URL.Path,
		Body:   body,
	})
	rt.mu.Unlock()

	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"msg-1"}`)),
		Request:    req,
	}, nil
}

func (rt *cmdRoundTripper) snapshot() []recordedCmdReq {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]recordedCmdReq, len(rt.requests))
	copy(out, rt.requests)
	return out
}

func TestAutoOnAndDailyEasternRollover(t *testing.T) {
	nyLoc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation America/New_York: %v", err)
	}

	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	seedEntry(t, db, "12-07", "sha-dec7", "Dec 7 Title", false)
	seedEntry(t, db, "12-08", "sha-dec8", "Dec 8 Title", false)
	seedEntry(t, db, "12-09", "sha-dec9", "Dec 9 Title", false)

	rt := &cmdRoundTripper{}
	s, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	s.Client = &http.Client{Transport: rt}
	s.StateEnabled = true

	// 2026-12-08 23:30:00 America/New_York equals 2026-12-09 04:30:00 UTC.
	h := &commands.Handler{
		DB:        db,
		Blobs:     &memoryBlobStore{publicBaseURL: "https://cdn.example.com"},
		Location:  nyLoc,
		PostHour:  0,
		PostDelay: 10 * time.Second,
		Now:       func() time.Time { return time.Date(2026, time.December, 8, 23, 30, 0, 0, nyLoc) },
		Logger:    log.New(io.Discard, "", 0),
	}

	autoInter := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "int-auto",
			AppID:     "app-1",
			Token:     "tok-auto",
			Type:      discordgo.InteractionApplicationCommand,
			GuildID:   "g-auto",
			ChannelID: "ch-auto",
			Member: &discordgo.Member{
				Permissions: discordgo.PermissionManageServer,
				User:        &discordgo.User{ID: "u-admin"},
			},
			Data: discordgo.ApplicationCommandInteractionData{
				Name: "auto",
				Options: []*discordgo.ApplicationCommandInteractionDataOption{
					{Name: "on", Type: discordgo.ApplicationCommandOptionSubCommand},
				},
			},
		},
	}
	h.HandleCommand(s, autoInter)

	reqs := rt.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request after /auto on, got %d", len(reqs))
	}
	var autoResp discordgo.InteractionResponse
	if err := json.Unmarshal([]byte(reqs[0].Body), &autoResp); err != nil {
		t.Fatalf("unmarshal /auto on response: %v", err)
	}
	wantAuto := "Automatic daily AniDay posts enabled in <#ch-auto> at 00:00:10 (America/New_York)."
	if autoResp.Data == nil || autoResp.Data.Content != wantAuto {
		t.Fatalf("unexpected /auto on reply: %+v", autoResp.Data)
	}
	sub, err := db.GetSubscription(context.Background(), "g-auto")
	if err != nil || sub == nil || !sub.Enabled || sub.ChannelID != "ch-auto" || sub.PostHour != 0 {
		t.Fatalf("unexpected stored subscription after /auto on: sub=%+v err=%v", sub, err)
	}

	dailyInter := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "int-daily",
			AppID:     "app-1",
			Token:     "tok-daily",
			Type:      discordgo.InteractionApplicationCommand,
			GuildID:   "g-auto",
			ChannelID: "ch-auto",
			Data:      discordgo.ApplicationCommandInteractionData{Name: "daily"},
		},
	}
	h.HandleCommand(s, dailyInter)

	reqs = rt.snapshot()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 total requests after /daily, got %d", len(reqs))
	}
	if !strings.Contains(reqs[2].Body, "December 08") || !strings.Contains(reqs[2].Body, "Dec 8 Title") {
		t.Fatalf("expected /daily at 23:30 EST to show December 08, got %s", reqs[2].Body)
	}

	yestInter := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:        "int-yest",
			AppID:     "app-1",
			Token:     "tok-yest",
			Type:      discordgo.InteractionApplicationCommand,
			GuildID:   "g-auto",
			ChannelID: "ch-auto",
			Data:      discordgo.ApplicationCommandInteractionData{Name: "yesterday"},
		},
	}
	h.HandleCommand(s, yestInter)

	reqs = rt.snapshot()
	if len(reqs) != 5 {
		t.Fatalf("expected 5 total requests after /yesterday, got %d", len(reqs))
	}
	if !strings.Contains(reqs[4].Body, "December 07") || !strings.Contains(reqs[4].Body, "Dec 7 Title") {
		t.Fatalf("expected /yesterday at 23:30 EST to show December 07, got %s", reqs[4].Body)
	}
}
