package commands

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
)

const (
	maxSubmitImageBytes int64 = 25 << 20
	maxGlobalPending          = 100
	maxUserPending            = 5
	submitTimeout             = 45 * time.Second
)

// handleSubmit processes /submit: validates input and rate limits before
// deferring ephemerally, downloading and hashing the image, deduplicating
// against fixed/recurring entries and pending rows, optionally enriching via
// AniList (skipped for GAME/OTHER), staging bytes, and posting a review card.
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

	imgBytes, err := media.DownloadDiscordAttachment(ctx, req.attachment.URL, maxSubmitImageBytes)
	if err != nil {
		h.editText(s, i, downloadErrorMessage(err))
		return
	}

	info, err := media.AnalyzeImage(imgBytes)
	if err != nil {
		h.logf("submit analyze image failed: %v", err)
		h.editText(s, i, "Could not decode image. Please upload a valid PNG, JPEG, GIF, or WebP file.")
		return
	}

	if dup, err := h.isDuplicateForDay(ctx, req.dayKey, info.SHA256, info.PHashHex); err != nil {
		h.logf("submit dedupe check failed: %v", err)
		h.editText(s, i, "Failed to check existing entries. Please try again.")
		return
	} else if dup {
		h.editText(s, i, duplicateSubmissionReply(req.dayLabel))
		return
	}

	pendingKey, err := buildUniquePendingKey(info.SHA256, info.Ext)
	if err != nil {
		h.logf("submit build pending key failed: %v", err)
		h.editText(s, i, "Failed to prepare submission storage. Please try again.")
		return
	}

	sub := models.Submission{
		Month:         req.month,
		Day:           req.day,
		DayKey:        req.dayKey,
		PendingKey:    pendingKey,
		SHA256:        info.SHA256,
		PHash:         info.PHashHex,
		Width:         info.Width,
		Height:        info.Height,
		IsNSFW:        req.userNSFW,
		SubmitterID:   req.submitterID,
		SubmitterName: req.submitterName,
		SourceGuildID: i.GuildID,
		Title:         req.title,
		MediaType:     req.mediaType,
	}

	if req.title != "" && h.AniList != nil && !isNonAniListMediaType(req.mediaType) {
		if found, err := h.lookupAniListByTitle(ctx, req.title, req.mediaType); err != nil {
			h.logf("submit anilist lookup failed for %q: %v", req.title, err)
		} else if found != nil {
			applyAniListMetadata(&sub, found, req.userNSFW)
		}
	}

	subID, err := h.DB.CreateSubmission(ctx, &sub, maxGlobalPending, maxUserPending)
	if err != nil {
		h.handleCreateSubmissionError(s, i, err, req.dayLabel)
		return
	}

	if err := h.Blobs.PutPending(ctx, sub.PendingKey, imgBytes); err != nil {
		h.logf("submit stage image failed sub=%d: %v", subID, err)
		_ = h.DB.DeleteSubmission(ctx, subID)
		h.editText(s, i, "Failed to stage image for review. Please try again.")
		return
	}

	msg, err := s.ChannelMessageSendComplex(req.reviewChannelID, &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{helpers.BuildReviewEmbed(sub, "")},
		Components: []discordgo.MessageComponent{helpers.BuildReviewRow(sub.ID, false)},
		Files: []*discordgo.File{
			{
				Name:        path.Base(sub.PendingKey),
				ContentType: info.ContentType,
				Reader:      bytes.NewReader(imgBytes),
			},
		},
	})
	if err != nil {
		h.logf("submit post review card failed sub=%d: %v", subID, err)
		_ = h.Blobs.DeletePending(ctx, sub.PendingKey)
		_ = h.DB.DeleteSubmission(ctx, subID)
		h.editText(s, i, "Failed to send your submission to the review channel. Please try again.")
		return
	}

	if err := h.DB.SetSubmissionReviewMessage(ctx, sub.ID, req.reviewChannelID, msg.ID); err != nil {
		h.logf("submit save review message id failed sub=%d: %v", sub.ID, err)
	}

	h.editText(
		s,
		i,
		fmt.Sprintf("Thanks! Your submission (#%d) for %s has been queued for moderator review.", sub.ID, req.dayLabel),
	)
}
