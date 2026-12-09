package commands

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/submitapi"
)

type validatedSubmit struct {
	dayKey        string
	attachment    *discordgo.MessageAttachment
	submitterID   string
	submitterName string
	title         string
	mediaType     string
	userNSFW      bool
}

// validateSubmitInput runs the Discord-only /submit checks (submissions
// enabled, date parsing, attachment present, size <= submitapi.MaxImageBytes,
// Discord CDN URL) before deferring or downloading. Every other rule lives
// in SubmitImage; handleSubmit only pre-runs checkSubmitter.
func (h *Handler) validateSubmitInput(i *discordgo.InteractionCreate) (validatedSubmit, string) {
	// SubmitImage repeats this; checking here answers at once, before deferring.
	if strings.TrimSpace(h.ReviewChannelID) == "" {
		return validatedSubmit{}, submitMessage(submitapi.StatusDisabled, "", 0)
	}

	rawDate := strings.TrimSpace(optionString(i, "date"))
	if rawDate == "" {
		return validatedSubmit{}, "Please provide a calendar date (e.g. MM-DD, Dec 08, or yesterday)."
	}

	dayKey, _, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		return validatedSubmit{}, err.Error()
	}

	att := optionAttachment(i, "image")
	if att == nil {
		return validatedSubmit{}, "Please attach an image file to submit."
	}
	if att.Size > submitapi.MaxImageBytes {
		return validatedSubmit{}, msgTooLarge
	}
	if err := media.ValidateDiscordAttachmentURL(att.URL); err != nil {
		return validatedSubmit{}, "Attachment URL must come from Discord CDN over HTTPS."
	}

	submitterID, submitterName := interactionUser(i)

	return validatedSubmit{
		dayKey:        dayKey,
		attachment:    att,
		submitterID:   submitterID,
		submitterName: submitterName,
		title:         strings.TrimSpace(optionString(i, "title")),
		mediaType:     optionString(i, "media_type"),
		userNSFW:      optionBool(i, "nsfw"),
	}, ""
}

// buildUniquePendingKey builds "<rand8>_<sha12><ext>" using crypto/rand so
// identical images submitted for different calendar dates never collide on disk.
func buildUniquePendingKey(sha256Hex, ext string) (string, error) {
	if len(sha256Hex) < 12 {
		return "", fmt.Errorf("short sha256 %q", sha256Hex)
	}

	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}

	return fmt.Sprintf("%s_%s%s", hex.EncodeToString(buf[:]), sha256Hex[:12], ext), nil
}

// optionAttachment looks up an attachment option by name and resolves the
// corresponding MessageAttachment from Discord's Resolved map (nil if absent).
func optionAttachment(i *discordgo.InteractionCreate, name string) *discordgo.MessageAttachment {
	data := i.ApplicationCommandData()
	if data.Resolved == nil || len(data.Resolved.Attachments) == 0 {
		return nil
	}

	for _, opt := range data.Options {
		if opt.Name == name {
			if id, ok := opt.Value.(string); ok {
				return data.Resolved.Attachments[id]
			}
		}
	}

	return nil
}

func optionBool(i *discordgo.InteractionCreate, name string) bool {
	for _, opt := range i.ApplicationCommandData().Options {
		if opt.Name == name {
			return opt.BoolValue()
		}
	}

	return false
}

func downloadErrorMessage(err error) string {
	switch {
	case errors.Is(err, media.ErrAttachmentTooLarge):
		return msgTooLarge
	case errors.Is(err, media.ErrNonImageAttachment):
		return "Attached file is not a supported image (PNG, JPEG, GIF, or WebP)."
	case errors.Is(err, media.ErrDisallowedAttachmentURL):
		return "Attachment URL must come from Discord CDN over HTTPS."
	default:
		return "Failed to download the attached image. Please try again."
	}
}
