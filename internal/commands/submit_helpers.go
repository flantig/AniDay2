package commands

import (
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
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
