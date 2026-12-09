package commands

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const interactionTimeout = 10 * time.Second

// AniListClient defines the AniList lookup methods used by /submit and review modals.
type AniListClient interface {
	LookupByID(ctx context.Context, id int) (*models.AniListMedia, error)
	LookupByTitle(ctx context.Context, title, mediaType string) (*models.AniListMedia, error)
}

type Handler struct {
	DB              *store.DB
	Blobs           store.BlobStore
	AniList         AniListClient
	ReviewPoster    ReviewPoster
	ReviewDeleter   func(channelID, messageID string) error // removes an orphaned card; nil skips
	ReviewChannelID string
	OwnerUserID     string
	Location        *time.Location
	PostHour        int
	PostDelay       time.Duration
	Now             func() time.Time
	Logger          *log.Logger

	attempts failedAttempts // zero value ready; shared by Discord and web
}

// HandleCommand routes an ApplicationCommand interaction to its handler by
// command name. The /yesterday command reuses handleDaily with the "yesterday"
// date keyword.
func (h *Handler) HandleCommand(s *discordgo.Session, i *discordgo.InteractionCreate) {
	switch i.ApplicationCommandData().Name {
	case "daily":
		h.handleDaily(s, i, optionString(i, "date"))
	case "yesterday":
		h.handleDaily(s, i, "yesterday")
	case "random":
		h.handleRandom(s, i)
	case "auto":
		h.handleAuto(s, i)
	case "nsfw":
		h.handleNSFW(s, i)
	case "submit":
		h.handleSubmit(s, i)
	}
}

// HandleButton processes stateless pagination and More/Less toggles by
// deferring an in-place message update, re-checking live dual-gate NSFW state,
// and requerying the day's entries. Out-of-range indices are clamped, empty
// results clear stale embeds/buttons/attachments, and local images are replaced.
func (h *Handler) HandleButton(s *discordgo.Session, i *discordgo.InteractionCreate) {
	state, ok := helpers.ParseButtonID(i.MessageComponentData().CustomID)
	if !ok {
		return
	}

	if err := deferResponse(s, i, discordgo.InteractionResponseDeferredMessageUpdate); err != nil {
		h.logf("button defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	allowNSFW := h.IsNSFWAllowed(ctx, SessionChannelFetcher(s), i.GuildID, i.ChannelID)
	entries, err := h.DB.ListByDayKey(ctx, state.DayKey, allowNSFW)
	if err != nil {
		h.logf("button query failed: %v", err)
		h.editText(s, i, "Failed to load entries. Please try again.")
		return
	}

	if len(entries) == 0 {
		label := helpers.FormatDayLabel(state.DayKey)
		h.editClearedText(s, i, fmt.Sprintf("No entries are available for %s in this channel.", label))
		return
	}

	idx := clampIndex(state.Index, len(entries))
	payload, err := helpers.BuildEntryPayload(ctx, h.Blobs, entries[idx], idx, len(entries), state.Expanded)
	if err != nil {
		h.logf("button build payload failed: %v", err)
		h.editText(s, i, "Failed to load entry image.")
		return
	}

	h.editPayload(s, i, payload, true)
}

// handleDaily defers a public reply before parsing rawDate in the configured
// timezone and querying SQLite so image loading cannot hit Discord's 3-second
// interaction deadline. Always starts on page 1 collapsed (expanded=false)
// without clearing prior attachments because the deferred response has none yet.
func (h *Handler) handleDaily(s *discordgo.Session, i *discordgo.InteractionCreate, rawDate string) {
	if err := deferResponse(s, i, discordgo.InteractionResponseDeferredChannelMessageWithSource); err != nil {
		h.logf("daily defer failed: %v", err)
		return
	}

	dayKey, label, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		h.editText(s, i, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	allowNSFW := h.IsNSFWAllowed(ctx, SessionChannelFetcher(s), i.GuildID, i.ChannelID)
	entries, err := h.DB.ListByDayKey(ctx, dayKey, allowNSFW)
	if err != nil {
		h.logf("daily query failed: %v", err)
		h.editText(s, i, "Failed to load entries. Please try again.")
		return
	}

	if len(entries) == 0 {
		h.editText(s, i, fmt.Sprintf("No AniDay entries found for %s.", label))
		return
	}

	payload, err := helpers.BuildEntryPayload(ctx, h.Blobs, entries[0], 0, len(entries), false)
	if err != nil {
		h.logf("daily build payload failed: %v", err)
		h.editText(s, i, "Failed to load entry image.")
		return
	}

	h.editPayload(s, i, payload, false)
}

// handleRandom defers a public reply, selects a random entry permitted in the
// current channel, and resolves its day position via EntryIndexInDay so
// pagination buttons work on the result. Falls back to page 1/1 if the index
// lookup fails or returns zero entries.
func (h *Handler) handleRandom(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if err := deferResponse(s, i, discordgo.InteractionResponseDeferredChannelMessageWithSource); err != nil {
		h.logf("random defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	allowNSFW := h.IsNSFWAllowed(ctx, SessionChannelFetcher(s), i.GuildID, i.ChannelID)
	entry, err := h.DB.RandomEntry(ctx, allowNSFW)
	if err != nil {
		h.logf("random query failed: %v", err)
		h.editText(s, i, "Failed to load a random entry. Please try again.")
		return
	}

	if entry == nil {
		h.editText(s, i, "No AniDay entries found in the archive.")
		return
	}

	idx, total, err := h.DB.EntryIndexInDay(ctx, entry.ID, entry.DayKey, allowNSFW)
	if err != nil || total <= 0 {
		idx, total = 0, 1
	}

	payload, err := helpers.BuildEntryPayload(ctx, h.Blobs, *entry, idx, total, false)
	if err != nil {
		h.logf("random build payload failed: %v", err)
		h.editText(s, i, "Failed to load entry image.")
		return
	}

	h.editPayload(s, i, payload, false)
}

func clampIndex(idx, total int) int {
	if idx < 0 {
		return 0
	}
	if idx >= total {
		return total - 1
	}

	return idx
}
