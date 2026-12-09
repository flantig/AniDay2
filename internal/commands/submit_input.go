package commands

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
)

type validatedSubmit struct {
	reviewChannelID string
	month           int
	day             int
	dayKey          string
	dayLabel        string
	attachment      *discordgo.MessageAttachment
	submitterID     string
	submitterName   string
	title           string
	mediaType       string
	userNSFW        bool
}

// validateSubmitInput runs all cheap /submit checks (review channel enabled,
// date parsing, attachment size <= 25 MB, Discord CDN URL check, and per-user
// rate limit) before deferring, downloading image bytes, or calling AniList.
func (h *Handler) validateSubmitInput(i *discordgo.InteractionCreate) (validatedSubmit, string) {
	reviewCh := strings.TrimSpace(h.ReviewChannelID)
	if reviewCh == "" {
		return validatedSubmit{}, "Community submissions are currently disabled."
	}

	rawDate := strings.TrimSpace(optionString(i, "date"))
	if rawDate == "" {
		return validatedSubmit{}, "Please provide a calendar date (e.g. MM-DD, Dec 08, or yesterday)."
	}

	dayKey, _, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		return validatedSubmit{}, err.Error()
	}
	month, day, ok := helpers.ParseDayKey(dayKey)
	if !ok {
		return validatedSubmit{}, "Invalid calendar date."
	}

	att := optionAttachment(i, "image")
	if att == nil {
		return validatedSubmit{}, "Please attach an image file to submit."
	}
	if int64(att.Size) > maxSubmitImageBytes {
		return validatedSubmit{}, "Image is too large (maximum allowed size is 25 MB)."
	}
	if err := media.ValidateDiscordAttachmentURL(att.URL); err != nil {
		return validatedSubmit{}, "Attachment URL must come from Discord CDN over HTTPS."
	}

	submitterID, submitterName := interactionUser(i)
	if h.SubmitLimiter != nil && submitterID != "" {
		if allowed, retryAfter := h.SubmitLimiter.Allow(submitterID); !allowed {
			return validatedSubmit{}, fmt.Sprintf(
				"You have reached the submission rate limit. Please try again in %s.",
				formatRetryAfter(retryAfter),
			)
		}
	}

	mediaType, ok := NormalizeMediaType(optionString(i, "media_type"))
	if !ok {
		mediaType = models.MediaTypeUnknown
	}

	return validatedSubmit{
		reviewChannelID: reviewCh,
		month:           month,
		day:             day,
		dayKey:          dayKey,
		dayLabel:        helpers.FormatDayLabel(dayKey),
		attachment:      att,
		submitterID:     submitterID,
		submitterName:   submitterName,
		title:           strings.TrimSpace(optionString(i, "title")),
		mediaType:       mediaType,
		userNSFW:        optionBool(i, "nsfw"),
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
