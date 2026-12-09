package commands

import (
	"context"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

// handleSubmit processes /submit: runs the Discord-only checks in
// validateSubmitInput before deferring ephemerally, skips the download when
// usedTodaysSlot says today's slot is gone (a failed lookup just proceeds),
// downloads the attachment (capped at submitapi.MaxImageBytes), then hands
// everything else to SubmitImage, which repeats the daily check, and shows
// its message. The download has its own submitTimeout; SubmitImage starts a
// fresh one.
func (h *Handler) handleSubmit(s *discordgo.Session, i *discordgo.InteractionCreate) {
	req, rejectMsg := h.validateSubmitInput(i)
	if rejectMsg != "" {
		h.replyEphemeral(s, i, rejectMsg)
		return
	}

	if err := deferEphemeral(s, i); err != nil {
		h.logf("submit defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), submitTimeout)
	defer cancel()

	if _, taken, err := h.usedTodaysSlot(ctx, req.submitterID, h.nowLocal()); err != nil {
		h.logf("submit daily pre-check failed: %v", err)
	} else if taken {
		h.editText(s, i, submitMessage(submitapi.StatusDailyLimit, "", 0))
		return
	}

	imgBytes, err := media.DownloadDiscordAttachment(ctx, req.attachment.URL, submitapi.MaxImageBytes)
	if err != nil {
		h.editText(s, i, downloadErrorMessage(err))
		return
	}

	res := h.SubmitImage(ctx, SubmitInput{
		DayKey:        req.dayKey,
		Image:         imgBytes,
		SubmitterID:   req.submitterID,
		SubmitterName: req.submitterName,
		SourceGuildID: i.GuildID,
		Source:        models.SubmissionSourceDiscord,
		Title:         req.title,
		MediaType:     req.mediaType,
		NSFW:          req.userNSFW,
	})
	h.editText(s, i, res.Message)
}

// isDuplicateForDay checks both live entries (including NSFW via allowNSFW=true)
// and pending submissions for dayKey against exact SHA-256 or dHash proximity.
func (h *Handler) isDuplicateForDay(ctx context.Context, dayKey, sha, phash string) (bool, error) {
	entries, err := h.DB.ListByDayKey(ctx, dayKey, true)
	if err != nil {
		return false, err
	}
	if hasDuplicateInEntries(sha, phash, entries) {
		return true, nil
	}

	pending, err := h.DB.ListPendingByDayKey(ctx, dayKey)
	if err != nil {
		return false, err
	}

	return hasDuplicateInPending(sha, phash, pending, 0), nil
}
