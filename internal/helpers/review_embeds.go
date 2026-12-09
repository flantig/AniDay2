package helpers

import (
	"fmt"
	"path"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
)

const (
	reviewColorPending  = 0x5865F2
	reviewColorApproved = 0x57F287
	reviewColorRejected = 0xED4245
)

// BuildReviewEmbed builds the moderator review card for a community submission.
// Uses attachment://<basename> for PendingKey so edits with Attachments: nil
// preserve the staged Discord image; status sets blurple, green, or red color.
func BuildReviewEmbed(sub models.Submission, note string) *discordgo.MessageEmbed {
	title := strings.TrimSpace(sub.Title)
	if title == "" {
		title = "Unknown"
	}

	dayLabel := FormatDayLabel(sub.DayKey)
	statusLabel, color := reviewStatusStyle(sub.Status)

	embed := &discordgo.MessageEmbed{
		Title:       fmt.Sprintf("Submission #%d | %s", sub.ID, dayLabel),
		Description: fmt.Sprintf("**%s**", sanitizeCredit(title)),
		Color:       color,
		Fields: []*discordgo.MessageEmbedField{
			{
				Name:  "Details",
				Value: formatReviewDetails(sub, dayLabel),
			},
			{
				Name:  "Synopsis",
				Value: formatSynopsis(sub.Description),
			},
		},
		Footer: &discordgo.MessageEmbedFooter{
			Text: formatReviewFooter(statusLabel, sub.Width, sub.Height),
		},
	}

	if pending := strings.TrimSpace(sub.PendingKey); pending != "" {
		filename := path.Base(strings.ReplaceAll(pending, "\\", "/"))
		embed.Image = &discordgo.MessageEmbedImage{
			URL: "attachment://" + filename,
		}
	}

	if trimmedNote := strings.TrimSpace(note); trimmedNote != "" {
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  "Note",
			Value: TruncateRunes(trimmedNote, 1024),
		})
	}

	return embed
}

func reviewStatusStyle(status string) (string, int) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case models.SubmissionStatusApproved:
		return "Approved", reviewColorApproved
	case models.SubmissionStatusRejected:
		return "Rejected", reviewColorRejected
	default:
		return "Pending", reviewColorPending
	}
}

// formatReviewDetails renders the moderator Details field (date, media type,
// NSFW, score, genres, episode/chapter length, AniList link, sanitized
// submitter credit and submission source) using Chapters for MANGA when
// available.
func formatReviewDetails(sub models.Submission, dayLabel string) string {
	mediaType := strings.TrimSpace(sub.MediaType)
	if mediaType == "" {
		mediaType = models.MediaTypeUnknown
	}

	nsfwText := "No"
	if sub.IsNSFW {
		nsfwText = "Yes"
	}

	score := strings.TrimSpace(sub.Score)
	if score == "" {
		score = "N/A"
	}

	genres := "Unknown"
	if len(sub.Genres) > 0 {
		genres = strings.Join(sub.Genres, ", ")
	}

	lines := []string{
		fmt.Sprintf("**Date:** %s (%s)", dayLabel, sub.DayKey),
		fmt.Sprintf("**Media Type:** %s", mediaType),
		fmt.Sprintf("**NSFW:** %s", nsfwText),
		fmt.Sprintf("**Score:** %s", score),
		fmt.Sprintf("**Genres:** %s", genres),
	}

	switch {
	case mediaType == models.MediaTypeManga && sub.Chapters > 0:
		lines = append(lines, fmt.Sprintf("**Chapters:** %d", sub.Chapters))
	case sub.Episodes > 0:
		lines = append(lines, fmt.Sprintf("**Episodes:** %d", sub.Episodes))
	case sub.Chapters > 0:
		lines = append(lines, fmt.Sprintf("**Chapters:** %d", sub.Chapters))
	}

	if url := strings.TrimSpace(sub.AniListURL); url != "" {
		if sub.AniListID > 0 {
			lines = append(lines, fmt.Sprintf("**AniList:** [Link](%s) (#%d)", url, sub.AniListID))
		} else {
			lines = append(lines, fmt.Sprintf("**AniList:** [Link](%s)", url))
		}
	} else {
		lines = append(lines, "**AniList:** Not linked")
	}

	submitter := sanitizeCredit(sub.SubmitterName)
	if submitter == "" {
		submitter = "Unknown"
	}
	if id := strings.TrimSpace(sub.SubmitterID); id != "" {
		lines = append(lines, fmt.Sprintf("**Submitted by:** %s (%s)", submitter, id))
	} else {
		lines = append(lines, fmt.Sprintf("**Submitted by:** %s", submitter))
	}
	lines = append(lines, fmt.Sprintf("**Source:** %s", reviewSourceLabel(sub.Source)))

	return strings.Join(lines, "\n")
}

func formatReviewFooter(statusLabel string, width, height int) string {
	if width > 0 && height > 0 {
		return fmt.Sprintf("Status: %s | %dx%d", statusLabel, width, height)
	}

	return fmt.Sprintf("Status: %s", statusLabel)
}

// reviewSourceLabel names where a submission came from on the review card.
// Rows from before web submissions have an empty source and came from Discord.
func reviewSourceLabel(source string) string {
	if source == models.SubmissionSourceWeb {
		return "pelicanhouse.cc"
	}

	return "Discord"
}
