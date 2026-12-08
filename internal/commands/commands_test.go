package commands_test

import (
	"context"
	"errors"
	"io"
	"log"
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
		DB:    db,
		Blobs: &memoryBlobStore{publicBaseURL: "https://cdn.example.com"},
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
