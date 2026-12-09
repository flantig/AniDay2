package commands

import (
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
)

const (
	modalPrefix        = "submodal"
	modalKindDetails   = "details"
	modalKindSynopsis  = "synopsis"
	modalMaxSynopsis   = 1000
	modalMaxTitle      = 200
	modalMaxGenres     = 200
	modalMaxShortField = 32
	modalMaxTinyField  = 16
	modalMaxNSFWField  = 8

	// DetailsMediaTypeLabel stays within Discord's strict 45-character TextInput.Label ceiling.
	DetailsMediaTypeLabel = "Media Type (ANIME/MANGA/GAME/OTHER)"
)

// buildDetailsModal constructs the 5-input Edit Details modal for a pending
// submission. Labels stay within Discord's 45-char cap and prefilled values
// are clamped to each TextInput's MaxLength.
func buildDetailsModal(sub models.Submission) *discordgo.InteractionResponseData {
	return &discordgo.InteractionResponseData{
		CustomID: fmt.Sprintf("%s:%s:%d", modalPrefix, modalKindDetails, sub.ID),
		Title:    fmt.Sprintf("Edit Details (#%d)", sub.ID),
		Components: []discordgo.MessageComponent{
			textInputRow("date", "Date (MM-DD or Dec 08)", discordgo.TextInputShort, true, modalMaxShortField, sub.DayKey),
			textInputRow("title", "Title", discordgo.TextInputShort, false, modalMaxTitle, sub.Title),
			textInputRow("anilist_id", "AniList ID (optional number)", discordgo.TextInputShort, false, modalMaxTinyField, formatOptionalPositive(sub.AniListID)),
			textInputRow("media_type", DetailsMediaTypeLabel, discordgo.TextInputShort, false, modalMaxTinyField, sub.MediaType),
			textInputRow("nsfw", "NSFW (yes or no)", discordgo.TextInputShort, false, modalMaxNSFWField, formatYesNo(sub.IsNSFW)),
		},
	}
}

// buildSynopsisModal constructs the 4-input Edit Synopsis modal for a pending
// submission, clamping prefilled synopsis text to 1000 runes via TruncateRunes.
func buildSynopsisModal(sub models.Submission) *discordgo.InteractionResponseData {
	return &discordgo.InteractionResponseData{
		CustomID: fmt.Sprintf("%s:%s:%d", modalPrefix, modalKindSynopsis, sub.ID),
		Title:    fmt.Sprintf("Edit Synopsis (#%d)", sub.ID),
		Components: []discordgo.MessageComponent{
			textInputRow("synopsis", "Synopsis", discordgo.TextInputParagraph, false, modalMaxSynopsis, sub.Description),
			textInputRow("score", "Score (e.g. 84%)", discordgo.TextInputShort, false, modalMaxTinyField, sub.Score),
			textInputRow("genres", "Genres (comma-separated)", discordgo.TextInputShort, false, modalMaxGenres, strings.Join(sub.Genres, ", ")),
			textInputRow("length", "Episodes or Chapters", discordgo.TextInputShort, false, modalMaxTinyField, formatSubmissionLength(sub)),
		},
	}
}

// extractModalValues reads TextInput values from modal submit components,
// accepting both pointer (*discordgo.ActionsRow/*discordgo.TextInput from
// discordgo's JSON unmarshaler) and value struct forms used in Go tests.
func extractModalValues(components []discordgo.MessageComponent) map[string]string {
	values := make(map[string]string)

	for _, comp := range components {
		var rowComps []discordgo.MessageComponent
		switch row := comp.(type) {
		case *discordgo.ActionsRow:
			if row != nil {
				rowComps = row.Components
			}
		case discordgo.ActionsRow:
			rowComps = row.Components
		}

		for _, child := range rowComps {
			switch input := child.(type) {
			case *discordgo.TextInput:
				if input != nil {
					values[input.CustomID] = input.Value
				}
			case discordgo.TextInput:
				values[input.CustomID] = input.Value
			}
		}
	}

	return values
}

// textInputRow builds a single-input ActionsRow and trims/clamps prefilled text
// to maxLen runes via TruncateRunes so Discord never rejects oversized defaults.
func textInputRow(
	customID string,
	label string,
	style discordgo.TextInputStyle,
	required bool,
	maxLen int,
	value string,
) discordgo.ActionsRow {
	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			discordgo.TextInput{
				CustomID:  customID,
				Label:     label,
				Style:     style,
				Required:  required,
				MaxLength: maxLen,
				Value:     helpers.TruncateRunes(strings.TrimSpace(value), maxLen),
			},
		},
	}
}
