package commands

import (
	"context"
	"fmt"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
)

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
	// Yearless button custom_ids evaluate weekday recurrence against the current
	// local year; clampIndex safely bounds any cross-year entry count difference.
	entries, err := h.DB.ListByDayKey(ctx, state.DayKey, h.nowLocal().Year(), allowNSFW)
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
// interaction deadline. Always starts on page 1 collapsed (expanded=false).
func (h *Handler) handleDaily(s *discordgo.Session, i *discordgo.InteractionCreate, rawDate string) {
	if err := deferResponse(s, i, discordgo.InteractionResponseDeferredChannelMessageWithSource); err != nil {
		h.logf("daily defer failed: %v", err)
		return
	}

	dayKey, year, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		h.editText(s, i, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	allowNSFW := h.IsNSFWAllowed(ctx, SessionChannelFetcher(s), i.GuildID, i.ChannelID)
	entries, err := h.DB.ListByDayKey(ctx, dayKey, year, allowNSFW)
	if err != nil {
		h.logf("daily query failed: %v", err)
		h.editText(s, i, "Failed to load entries. Please try again.")
		return
	}

	if len(entries) == 0 {
		h.editText(s, i, fmt.Sprintf("No AniDay entries found for %s.", helpers.FormatDayLabel(dayKey)))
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
// current channel, resolves weekday-recurring rows to a concrete MM-DD date,
// and computes its day index via EntryIndexInDay so pagination buttons work.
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

	queryYear := h.nowLocal().Year()
	if entry.Weekday != nil {
		if rk, rm, ry, ok := helpers.ResolveRecurringDayKey(entry.Month, entry.Day, *entry.Weekday, queryYear); ok {
			entry.DayKey, entry.Month, queryYear = rk, rm, ry
		}
	}

	idx, total, err := h.DB.EntryIndexInDay(ctx, entry.ID, entry.DayKey, queryYear, allowNSFW)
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
