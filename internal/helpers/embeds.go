package helpers

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const (
	embedAccentColor = 0x5865F2
	maxSynopsisRunes = 1016
	redditBaseURL    = "https://www.reddit.com"
)

var (
	htmlBreakRe = regexp.MustCompile(`(?i)<\s*br\s*/?\s*>`)
	htmlTagRe   = regexp.MustCompile(`<[^>]+>`)
	blankLineRe = regexp.MustCompile(`\n{3,}`)
)

type EntryPayload struct {
	Embed      *discordgo.MessageEmbed
	Components []discordgo.MessageComponent
	File       *discordgo.File
}

// BuildEntryPayload renders an AniDay entry into a Discord embed, optional local
// attachment, and stateless action row shared by commands, buttons, and scheduler.
// Expects a 0-based idx within total; when expanded is true, adds spoiler-wrapped
// Synopsis and Info fields alongside the image populated by attachImage.
func BuildEntryPayload(
	ctx context.Context,
	blobs store.BlobStore,
	entry models.Entry,
	idx int,
	total int,
	expanded bool,
) (EntryPayload, error) {
	title := strings.TrimSpace(entry.Title)
	if title == "" {
		title = "Unknown"
	}

	footerText := fmt.Sprintf("Page %d/%d", idx+1, total)
	if entry.IsNSFW {
		footerText += " | NSFW"
	}

	embed := &discordgo.MessageEmbed{
		Title:       FormatDayLabel(entry.DayKey),
		Description: fmt.Sprintf("**%s**", title),
		Color:       embedAccentColor,
		Footer: &discordgo.MessageEmbedFooter{
			Text: footerText,
		},
	}

	file, err := attachImage(ctx, blobs, entry.StorageKey, embed)
	if err != nil {
		return EntryPayload{}, err
	}

	if expanded {
		embed.Fields = []*discordgo.MessageEmbedField{
			{
				Name:  "Synopsis",
				Value: formatSynopsis(entry.Description),
			},
			{
				Name:  "Info",
				Value: formatInfo(entry),
			},
		}
	}

	return EntryPayload{
		Embed: embed,
		Components: []discordgo.MessageComponent{
			BuildActionRow(entry.DayKey, idx, total, expanded),
		},
		File: file,
	}, nil
}

// attachImage sets embed.Image from blobs either as a direct public URL (when
// UsesPublicURL is true, returning a nil File) or by reading local bytes and
// referencing attachment://<basename>. Returns (nil, nil) if blobs is nil or
// storageKey is blank.
func attachImage(
	ctx context.Context,
	blobs store.BlobStore,
	storageKey string,
	embed *discordgo.MessageEmbed,
) (*discordgo.File, error) {
	if blobs == nil || strings.TrimSpace(storageKey) == "" {
		return nil, nil
	}

	if blobs.UsesPublicURL() {
		if url := blobs.PublicURL(storageKey); url != "" {
			embed.Image = &discordgo.MessageEmbedImage{URL: url}
		}
		return nil, nil
	}

	data, err := blobs.Read(ctx, storageKey)
	if err != nil {
		return nil, err
	}

	filename := path.Base(strings.ReplaceAll(storageKey, "\\", "/"))
	embed.Image = &discordgo.MessageEmbedImage{URL: "attachment://" + filename}

	return &discordgo.File{
		Name:   filename,
		Reader: bytes.NewReader(data),
	}, nil
}

// formatSynopsis converts HTML breaks to newlines, strips remaining tags,
// unescapes entities, neutralizes embedded "||" sequences so Discord spoiler
// tags cannot close early, truncates safely to maxSynopsisRunes (1016 runes so
// the wrapped value stays within Discord's 1024-char field limit), and wraps in ||...||.
func formatSynopsis(raw string) string {
	clean := htmlBreakRe.ReplaceAllString(raw, "\n")
	clean = htmlTagRe.ReplaceAllString(clean, "")
	clean = html.UnescapeString(clean)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = blankLineRe.ReplaceAllString(clean, "\n\n")

	for strings.Contains(clean, "||") {
		clean = strings.ReplaceAll(clean, "||", "/")
	}

	clean = strings.TrimSpace(strings.Trim(clean, "|"))
	if clean == "" {
		clean = "No synopsis available."
	}

	clean = truncateRunes(clean, maxSynopsisRunes)
	clean = strings.TrimRight(clean, "|")

	return "||" + clean + "||"
}

// formatInfo builds the expanded embed's Info field from genres, score, length,
// and source links. For MANGA entries with chapters, prefers Chapters over
// Episodes; otherwise prefers positive Episodes before falling back to Chapters.
func formatInfo(entry models.Entry) string {
	var lines []string

	genres := "Unknown"
	if len(entry.Genres) > 0 {
		genres = strings.Join(entry.Genres, ", ")
	}
	lines = append(lines, fmt.Sprintf("**Genre:** %s", genres))

	rating := strings.TrimSpace(entry.Score)
	if rating == "" {
		rating = "N/A"
	}
	lines = append(lines, fmt.Sprintf("**Rating:** %s", rating))

	switch {
	case entry.MediaType == models.MediaTypeManga && entry.Chapters > 0:
		lines = append(lines, fmt.Sprintf("**Chapters:** %d", entry.Chapters))
	case entry.Episodes > 0:
		lines = append(lines, fmt.Sprintf("**Episodes:** %d", entry.Episodes))
	case entry.Chapters > 0:
		lines = append(lines, fmt.Sprintf("**Chapters:** %d", entry.Chapters))
	}

	if links := formatLinks(entry); links != "" {
		lines = append(lines, links)
	}

	return strings.Join(lines, "\n")
}

// formatLinks joins non-empty AniList and Reddit markdown links with " | ",
// crediting SourceAuthor on the Reddit link when present and resolving relative
// permalinks against redditBaseURL.
func formatLinks(entry models.Entry) string {
	var parts []string

	if url := strings.TrimSpace(entry.AniListURL); url != "" {
		parts = append(parts, fmt.Sprintf("[AniList](%s)", url))
	}

	if reddit := resolveRedditURL(entry.SourcePermalink); reddit != "" {
		label := "Reddit"
		if author := strings.TrimSpace(entry.SourceAuthor); author != "" {
			label = fmt.Sprintf("Reddit (u/%s)", author)
		}
		parts = append(parts, fmt.Sprintf("[%s](%s)", label, reddit))
	}

	return strings.Join(parts, " | ")
}

func resolveRedditURL(permalink string) string {
	trimmed := strings.TrimSpace(permalink)
	if trimmed == "" {
		return ""
	}

	if strings.HasPrefix(trimmed, "/") {
		return redditBaseURL + trimmed
	}

	return trimmed
}

// truncateRunes truncates s to at most max UTF-8 runes without splitting
// multi-byte characters, appending "..." when max > 3 and truncation occurs.
// Callers must pass max >= 0.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}

	if max <= 3 {
		return string([]rune(s)[:max])
	}

	return string([]rune(s)[:max-3]) + "..."
}
