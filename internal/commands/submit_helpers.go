package commands

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

// isAuthorizedReviewer verifies that the interaction originated in the configured
// ReviewChannelID and that the actor is OwnerUserID, a guild Administrator, or
// the guild owner. Fails closed when ReviewChannelID is empty or user is missing.
func (h *Handler) isAuthorizedReviewer(s *discordgo.Session, i *discordgo.InteractionCreate) bool {
	reviewCh := strings.TrimSpace(h.ReviewChannelID)
	if reviewCh == "" || i == nil || i.Interaction == nil || i.ChannelID != reviewCh {
		return false
	}

	actorID, _ := interactionUser(i)
	if owner := strings.TrimSpace(h.OwnerUserID); owner != "" && actorID != "" && actorID == owner {
		return true
	}

	if HasNSFWPermission(i, "") {
		return true
	}

	if i.GuildID != "" && i.Member != nil {
		guildOwner := lookupGuildOwnerID(s, i.GuildID)
		return HasNSFWPermission(i, guildOwner)
	}

	return false
}

// updateReviewCard edits the review channel message in place while keeping
// Attachments and Files nil so Discord preserves the original staged image.
func (h *Handler) updateReviewCard(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	sub models.Submission,
	note string,
	disabled bool,
) {
	chID := strings.TrimSpace(sub.ReviewChannelID)
	if chID == "" && i != nil {
		chID = i.ChannelID
	}

	msgID := strings.TrimSpace(sub.ReviewMessageID)
	if msgID == "" && i != nil && i.Message != nil {
		msgID = i.Message.ID
	}

	if chID == "" || msgID == "" {
		return
	}

	embeds := []*discordgo.MessageEmbed{helpers.BuildReviewEmbed(sub, note)}
	components := []discordgo.MessageComponent{helpers.BuildReviewRow(sub.ID, disabled)}

	edit := &discordgo.MessageEdit{
		Channel:    chID,
		ID:         msgID,
		Embeds:     &embeds,
		Components: &components,
	}

	if _, err := s.ChannelMessageEditComplex(edit); err != nil {
		h.logf("update review card sub=%d failed: %v", sub.ID, err)
	}
}

// handleCreateSubmissionError translates pending queue cap and duplicate errors
// into user-facing deferred replies and logs unexpected SQLite failures.
func (h *Handler) handleCreateSubmissionError(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	err error,
	dayLabel string,
) {
	switch {
	case errors.Is(err, store.ErrPendingQueueFull):
		h.editText(s, i, "The moderation queue is currently full (100 pending submissions). Please try again later.")
	case errors.Is(err, store.ErrUserPendingLimit):
		h.editText(s, i, "You already have 5 submissions awaiting review. Please wait for them to be reviewed first.")
	case errors.Is(err, store.ErrDuplicatePending):
		h.editText(s, i, duplicateSubmissionReply(dayLabel))
	default:
		h.logf("submit create row failed: %v", err)
		h.editText(s, i, "Failed to save your submission. Please try again.")
	}
}

func downloadErrorMessage(err error) string {
	switch {
	case errors.Is(err, media.ErrAttachmentTooLarge):
		return "Image is too large (maximum allowed size is 25 MB)."
	case errors.Is(err, media.ErrNonImageAttachment):
		return "Attached file is not a supported image (PNG, JPEG, GIF, or WebP)."
	case errors.Is(err, media.ErrDisallowedAttachmentURL):
		return "Attachment URL must come from Discord CDN over HTTPS."
	default:
		return "Failed to download the attached image. Please try again."
	}
}

// formatRetryAfter formats cooldown durations concisely for rate-limit replies,
// clamping sub-second waits to "1s" and rounding minute waits up to whole minutes.
func formatRetryAfter(d time.Duration) string {
	if d <= time.Minute {
		secs := int(d.Round(time.Second).Seconds())
		if secs < 1 {
			secs = 1
		}
		return fmt.Sprintf("%ds", secs)
	}

	mins := int((d + time.Minute - 1) / time.Minute)
	return fmt.Sprintf("%dm", mins)
}

func interactionActorLabel(i *discordgo.InteractionCreate) string {
	id, name := interactionUser(i)
	if name != "" {
		return name
	}
	if id != "" {
		return id
	}

	return "moderator"
}
