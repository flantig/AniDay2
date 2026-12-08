package commands

import (
	"context"
	"log"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
)

// ChannelFetcher resolves a Discord channel by ID (cache first, REST fallback).
type ChannelFetcher func(channelID string) (*discordgo.Channel, error)

// IsNSFWAllowed enforces the dual gate: both guild-level NSFW opt-in AND an
// age-restricted Discord channel (or thread inside an age-restricted parent).
func (h *Handler) IsNSFWAllowed(
	ctx context.Context,
	fetch ChannelFetcher,
	guildID string,
	channelID string,
) bool {
	if guildID == "" || channelID == "" || h.DB == nil {
		return false
	}

	sub, err := h.DB.GetSubscription(ctx, guildID)
	if err != nil || sub == nil || !sub.NSFWEnabled {
		return false
	}

	return IsChannelNSFW(fetch, channelID)
}

// IsChannelNSFW checks whether a channel (or a thread's parent channel) is marked NSFW.
func IsChannelNSFW(fetch ChannelFetcher, channelID string) bool {
	if fetch == nil || channelID == "" {
		return false
	}

	ch, err := fetch(channelID)
	if err != nil || ch == nil {
		return false
	}

	if ch.NSFW {
		return true
	}

	if ch.IsThread() && ch.ParentID != "" {
		parent, err := fetch(ch.ParentID)
		if err != nil || parent == nil {
			return false
		}
		return parent.NSFW
	}

	return false
}

func SessionChannelFetcher(s *discordgo.Session) ChannelFetcher {
	return func(channelID string) (*discordgo.Channel, error) {
		if s == nil {
			return nil, nil
		}

		if s.State != nil {
			if ch, err := s.State.Channel(channelID); err == nil && ch != nil {
				return ch, nil
			}
		}

		return s.Channel(channelID)
	}
}

func (h *Handler) editPayload(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	payload helpers.EntryPayload,
	replaceAttachments bool,
) {
	empty := ""
	embeds := []*discordgo.MessageEmbed{payload.Embed}
	components := payload.Components

	edit := &discordgo.WebhookEdit{
		Content:    &empty,
		Embeds:     &embeds,
		Components: &components,
	}

	if h.Blobs == nil || !h.Blobs.UsesPublicURL() {
		if replaceAttachments {
			clearAttachments := []*discordgo.MessageAttachment{}
			edit.Attachments = &clearAttachments
		}
		if payload.File != nil {
			edit.Files = []*discordgo.File{payload.File}
		}
	}

	if _, err := s.InteractionResponseEdit(i.Interaction, edit); err != nil {
		h.logf("edit payload failed: %v", err)
	}
}

func (h *Handler) editText(s *discordgo.Session, i *discordgo.InteractionCreate, msg string) {
	edit := &discordgo.WebhookEdit{
		Content: &msg,
	}

	if _, err := s.InteractionResponseEdit(i.Interaction, edit); err != nil {
		h.logf("edit text failed: %v", err)
	}
}

func (h *Handler) editClearedText(s *discordgo.Session, i *discordgo.InteractionCreate, msg string) {
	emptyEmbeds := []*discordgo.MessageEmbed{}
	emptyComponents := []discordgo.MessageComponent{}
	emptyAttachments := []*discordgo.MessageAttachment{}

	edit := &discordgo.WebhookEdit{
		Content:     &msg,
		Embeds:      &emptyEmbeds,
		Components:  &emptyComponents,
		Attachments: &emptyAttachments,
	}

	if _, err := s.InteractionResponseEdit(i.Interaction, edit); err != nil {
		h.logf("edit cleared text failed: %v", err)
	}
}

func (h *Handler) reply(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	msg string,
	flags discordgo.MessageFlags,
) {
	err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: msg,
			Flags:   flags,
		},
	})
	if err != nil {
		h.logf("interaction reply failed: %v", err)
	}
}

func (h *Handler) nowUTC() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}

	return time.Now().UTC()
}

func (h *Handler) logf(format string, args ...any) {
	if h.Logger != nil {
		h.Logger.Printf(format, args...)
		return
	}

	log.Printf(format, args...)
}

func deferResponse(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	kind discordgo.InteractionResponseType,
) error {
	return s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: kind,
	})
}

func optionString(i *discordgo.InteractionCreate, name string) string {
	for _, opt := range i.ApplicationCommandData().Options {
		if opt.Name == name {
			return opt.StringValue()
		}
	}

	return ""
}
