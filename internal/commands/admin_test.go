package commands_test

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/commands"
	"github.com/flantig/AniDay2/internal/store"
)

func TestHandleNSFWReplies(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	rt := &cmdRoundTripper{}
	s, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	s.Client = &http.Client{Transport: rt}
	s.StateEnabled = true

	h := &commands.Handler{
		DB:     db,
		Logger: log.New(io.Discard, "", 0),
	}

	makeNSFWInteraction := func(id, sub string) *discordgo.InteractionCreate {
		return &discordgo.InteractionCreate{
			Interaction: &discordgo.Interaction{
				ID:        id,
				AppID:     "app-1",
				Token:     "tok-" + id,
				Type:      discordgo.InteractionApplicationCommand,
				GuildID:   "g-nsfw",
				ChannelID: "ch-nsfw",
				Member: &discordgo.Member{
					Permissions: discordgo.PermissionAdministrator,
					User:        &discordgo.User{ID: "u-admin"},
				},
				Data: discordgo.ApplicationCommandInteractionData{
					Name: "nsfw",
					Options: []*discordgo.ApplicationCommandInteractionDataOption{
						{Name: sub, Type: discordgo.ApplicationCommandOptionSubCommand},
					},
				},
			},
		}
	}

	h.HandleCommand(s, makeNSFWInteraction("int-on", "on"))
	reqs := rt.snapshot()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request after /nsfw on, got %d", len(reqs))
	}

	var onResp discordgo.InteractionResponse
	if err := json.Unmarshal([]byte(reqs[0].Body), &onResp); err != nil {
		t.Fatalf("unmarshal /nsfw on response: %v", err)
	}
	wantOn := "NSFW entries are now enabled for this server. " +
		"By default NSFW is off; even while enabled, NSFW entries **only appear in age-restricted (NSFW-marked) channels**."
	if onResp.Data == nil || onResp.Data.Content != wantOn {
		t.Fatalf("unexpected /nsfw on reply: got %+v, want %q", onResp.Data, wantOn)
	}

	sub, err := db.GetSubscription(context.Background(), "g-nsfw")
	if err != nil || sub == nil || !sub.NSFWEnabled {
		t.Fatalf("expected NSFWEnabled=true after /nsfw on, got sub=%+v err=%v", sub, err)
	}

	h.HandleCommand(s, makeNSFWInteraction("int-off", "off"))
	reqs = rt.snapshot()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests after /nsfw off, got %d", len(reqs))
	}

	var offResp discordgo.InteractionResponse
	if err := json.Unmarshal([]byte(reqs[1].Body), &offResp); err != nil {
		t.Fatalf("unmarshal /nsfw off response: %v", err)
	}
	wantOff := "NSFW entries are now disabled server-wide. Only SFW entries will be shown, even in age-restricted channels."
	if offResp.Data == nil || offResp.Data.Content != wantOff {
		t.Fatalf("unexpected /nsfw off reply: got %+v, want %q", offResp.Data, wantOff)
	}

	sub, err = db.GetSubscription(context.Background(), "g-nsfw")
	if err != nil || sub == nil || sub.NSFWEnabled {
		t.Fatalf("expected NSFWEnabled=false after /nsfw off, got sub=%+v err=%v", sub, err)
	}
}
