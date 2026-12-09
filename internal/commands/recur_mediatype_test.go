package commands

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

func TestRandomWeekdayRecurrenceAndGameOtherShortCircuit(t *testing.T) {
	if utf8.RuneCountInString(DetailsMediaTypeLabel) > 45 {
		t.Fatalf("DetailsMediaTypeLabel length %d exceeds Discord 45-char cap", utf8.RuneCountInString(DetailsMediaTypeLabel))
	}
	for _, modal := range []*discordgo.InteractionResponseData{
		buildDetailsModal(models.Submission{ID: 1, DayKey: "08-20", MediaType: models.MediaTypeGame}),
		buildSynopsisModal(models.Submission{ID: 1, MediaType: models.MediaTypeOther}),
	} {
		for _, comp := range modal.Components {
			row := comp.(discordgo.ActionsRow)
			inp := row.Components[0].(discordgo.TextInput)
			if n := utf8.RuneCountInString(inp.Label); n == 0 || n > 45 {
				t.Fatalf("modal %s field %s label %q length=%d exceeds 45", modal.CustomID, inp.CustomID, inp.Label, n)
			}
		}
	}

	ctx := context.Background()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer db.Close()

	blobs := store.NewLocalStore(t.TempDir(), "https://cdn.example.com")
	tr := &mockDiscordTransport{}
	s := newMockDiscordSession(t, tr)
	aniStub := &stubAniListClient{
		byTitle: map[string]*models.AniListMedia{
			"persona 3": {ID: 14407, Title: "Persona 3 The Movie", MediaType: models.MediaTypeAnime},
		},
	}
	h := &Handler{
		DB:              db,
		Blobs:           blobs,
		AniList:         aniStub,
		ReviewChannelID: "rev-ch",
		Location:        time.UTC,
		Now:             func() time.Time { return time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC) },
		Logger:          log.New(io.Discard, "", 0),
	}

	// GAME and OTHER must short-circuit lookupAniListByTitle with 0 AniList calls.
	for _, mt := range []string{models.MediaTypeGame, models.MediaTypeOther} {
		got, err := h.lookupAniListByTitle(ctx, "Persona 3", mt)
		if err != nil || got != nil || aniStub.titleCalls != 0 {
			t.Fatalf("lookupAniListByTitle(%s) = (%+v, %v), calls=%d, want nil/0", mt, got, err, aniStub.titleCalls)
		}
	}

	// Changing modal MediaType from ANIME -> GAME clears stale AniList fields without calling AniList.
	sub := models.Submission{
		Month: 8, Day: 20, DayKey: "08-20", PendingKey: "1_0123456789ab.png",
		SHA256: "0123456789abcdef", PHash: "0123456789abcdef", Width: 800, Height: 600,
		SubmitterID: "u1", Title: "Persona 3 The Movie", MediaType: models.MediaTypeAnime,
		AniListID: 14407, AniListURL: "https://anilist.co/anime/14407",
		Description: "Stale anime synopsis", Score: "76%", Genres: []string{"Action"}, Episodes: 1, Chapters: 2,
	}
	if _, err := db.CreateSubmission(ctx, &sub, 100, 5); err != nil {
		t.Fatalf("CreateSubmission: %v", err)
	}
	h.HandleModalSubmit(s, buildDetailsModalSubmission(t, "08-20", "Persona 3", "14407", "GAME", "no"))
	updated, err := db.GetSubmission(ctx, sub.ID)
	if err != nil || updated == nil {
		t.Fatalf("GetSubmission: %v", err)
	}
	if aniStub.idCalls != 0 || aniStub.titleCalls != 0 ||
		updated.MediaType != models.MediaTypeGame || updated.Title != "Persona 3" ||
		updated.AniListID != 0 || updated.AniListURL != "" || updated.Score != "" ||
		updated.Episodes != 0 || updated.Chapters != 0 || len(updated.Genres) != 0 || updated.Description != "" {
		t.Fatalf("expected GAME modal edit to clear stale AniList metadata, got %+v", updated)
	}

	// /random on a recurring weekday entry (00-20, weekday=4) resolves to 08-20 in 2026 with valid button custom_ids.
	nowText := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.SQL().Exec(
		`INSERT INTO entries (id, month, day, day_key, weekday, storage_key, sha256, phash, width, height, is_nsfw, source_post_id, title, media_type, created_at)
		VALUES (548, 0, 20, '00-20', 4, '06-June/20/simpsons.jpg', '0123456789abcdef', '0123456789abcdef', 800, 600, 0, 'p548', 'The Simpsons', 'OTHER', ?)`,
		nowText,
	)
	if err != nil {
		t.Fatalf("insert entry 548: %v", err)
	}
	if dup, err := h.isDuplicateForDay(ctx, "05-20", "0123456789abcdef", ""); err != nil || !dup {
		t.Fatalf("expected year-independent duplicate hit on 05-20 in 2026, got dup=%v err=%v", dup, err)
	}

	before := len(tr.snapshot())
	h.HandleCommand(s, &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID: "int-rand", AppID: "app-1", Token: "tok-rand",
			Type: discordgo.InteractionApplicationCommand, GuildID: "g1", ChannelID: "ch1",
			Data: discordgo.ApplicationCommandInteractionData{Name: "random"},
		},
	})
	body := string(tr.snapshot()[before+1].Body)
	if !strings.Contains(body, "August 20") || !strings.Contains(body, "aniday:t:08-20:0:1") || strings.Contains(body, "00-20") {
		t.Fatalf("expected /random to resolve 00-20 -> August 20 (08-20), got %s", body)
	}
}
