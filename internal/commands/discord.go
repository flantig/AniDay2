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

// IsNSFWAllowed enforces the dual NSFW gate: guild-level opt-in in SQLite and
// an age-restricted Discord channel (or thread inside an age-restricted parent).
// Fails closed (returns false) in DMs, when DB is nil, or on any lookup error.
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

// IsChannelNSFW reports whether channelID is marked NSFW or is a thread whose
// parent channel is marked NSFW, since Discord threads inherit age-restriction
// from their parent. Fails closed on nil fetcher, empty ID, or lookup errors.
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

// SessionChannelFetcher returns a ChannelFetcher that checks discordgo's state
// cache before falling back to the REST API. Safe with a nil session, returning
// (nil, nil) so downstream NSFW checks fail closed.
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

// buildPayloadEdit constructs the WebhookEdit for a deferred entry response.
// Edit.Files is gated strictly on payload.File != nil (never UsesPublicURL) so
// R2-to-local failover still uploads fallback attachments, and replaceAttachments
// always sends an explicit empty Attachments slice so local-to-R2 recovery drops
// any stale attachment from the prior page.
func buildPayloadEdit(payload helpers.EntryPayload, replaceAttachments bool) *discordgo.WebhookEdit {
	empty := ""
	embeds := []*discordgo.MessageEmbed{payload.Embed}
	components := payload.Components

	edit := &discordgo.WebhookEdit{
		Content:    &empty,
		Embeds:     &embeds,
		Components: &components,
	}

	if replaceAttachments {
		clearAttachments := []*discordgo.MessageAttachment{}
		edit.Attachments = &clearAttachments
	}
	if payload.File != nil {
		edit.Files = []*discordgo.File{payload.File}
	}

	return edit
}

// editPayload updates a deferred interaction response with an entry's embed,
// action row, and optional image attachment built by buildPayloadEdit.
func (h *Handler) editPayload(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	payload helpers.EntryPayload,
	replaceAttachments bool,
) {
	edit := buildPayloadEdit(payload, replaceAttachments)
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

// editClearedText replaces a deferred component response with plain text while
// sending explicit empty slices for embeds, components, and attachments.
// Required when a button click yields no entries because nil slices in
// WebhookEdit leave existing Discord message elements intact.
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

// reply sends an immediate (non-deferred) interaction response with the given
// message flags. Must not be called after deferResponse, as Discord rejects a
// second initial response to the same interaction.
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

// nowLocal returns the current time in h.Location, falling back to UTC if
// h.Location is nil so tests and callers without an explicit zone stay deterministic.
func (h *Handler) nowLocal() time.Time {
	now := time.Now()
	if h.Now != nil {
		now = h.Now()
	}
	if h.Location != nil {
		return now.In(h.Location)
	}

	return now.UTC()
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

func deferEphemeral(s *discordgo.Session, i *discordgo.InteractionCreate) error {
	return s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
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

// interactionUser extracts a nil-safe user ID and display name from either
// Member.User (guild interaction) or User (DM interaction).
func interactionUser(i *discordgo.InteractionCreate) (string, string) {
	if i == nil || i.Interaction == nil {
		return "", ""
	}

	var u *discordgo.User
	if i.Member != nil && i.Member.User != nil {
		u = i.Member.User
	} else if i.User != nil {
		u = i.User
	}
	if u == nil {
		return "", ""
	}

	name := u.GlobalName
	if name == "" {
		name = u.Username
	}
	return u.ID, name
}

// SessionReviewPoster adapts s.ChannelMessageSendComplex to ReviewPoster so
// SubmitImage can post review cards without holding an interaction session.
func SessionReviewPoster(s *discordgo.Session) ReviewPoster {
	return func(channelID string, msg *discordgo.MessageSend) (*discordgo.Message, error) {
		return s.ChannelMessageSendComplex(channelID, msg)
	}
}

// SessionReviewDeleter adapts s.ChannelMessageDelete for Handler.ReviewDeleter.
func SessionReviewDeleter(s *discordgo.Session) func(channelID, messageID string) error {
	return func(channelID, messageID string) error {
		return s.ChannelMessageDelete(channelID, messageID)
	}
}
