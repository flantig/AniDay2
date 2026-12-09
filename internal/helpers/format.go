package helpers

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

const maxSynopsisRunes = 1016

var (
	htmlBreakRe = regexp.MustCompile(`(?i)<\s*br\s*/?\s*>`)
	htmlTagRe   = regexp.MustCompile(`<[^>]+>`)
	blankLineRe = regexp.MustCompile(`\n{3,}`)
)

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

	clean = TruncateRunes(clean, maxSynopsisRunes)
	clean = strings.TrimRight(clean, "|")

	return "||" + clean + "||"
}

// formatInfo builds the expanded embed's Info field from type, genres, score,
// length, and source links. Suppresses placeholder Unknown/N/A lines on GAME
// and OTHER entries when no genres or score were curated.
func formatInfo(entry models.Entry) string {
	var lines []string
	nonAniList := isNonAniListType(entry.MediaType)

	if typeLabel := formatMediaTypeLabel(entry.MediaType); typeLabel != "" {
		lines = append(lines, fmt.Sprintf("**Type:** %s", typeLabel))
	}

	if len(entry.Genres) > 0 {
		lines = append(lines, fmt.Sprintf("**Genre:** %s", strings.Join(entry.Genres, ", ")))
	} else if !nonAniList {
		lines = append(lines, "**Genre:** Unknown")
	}

	if rating := strings.TrimSpace(entry.Score); rating != "" {
		lines = append(lines, fmt.Sprintf("**Rating:** %s", rating))
	} else if !nonAniList {
		lines = append(lines, "**Rating:** N/A")
	}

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

// LinkLabel maps a curated source URL's host to a concise display label
// for Discord embeds and archive API clients, falling back to "Source".
func LinkLabel(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "Source"
	}

	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "anilist.co":
		return "AniList"
	case "metacritic.com":
		return "Metacritic"
	case "igdb.com":
		return "IGDB"
	case "imdb.com":
		return "IMDb"
	case "hololive.hololivepro.com", "hololivepro.com":
		return "hololive"
	case "en.wikipedia.org", "wikipedia.org":
		return "Wikipedia"
	default:
		return "Source"
	}
}

// formatLinks renders the external source link for public entry posts, or ""
// when none is set or the URL is not a valid https link. Community submitters
// are never credited publicly; moderators still see source_author on review cards.
func formatLinks(entry models.Entry) string {
	raw := strings.TrimSpace(entry.AniListURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return ""
	}

	return fmt.Sprintf("[%s](%s)", LinkLabel(raw), raw)
}

func formatMediaTypeLabel(mediaType string) string {
	switch strings.ToUpper(strings.TrimSpace(mediaType)) {
	case models.MediaTypeAnime:
		return "Anime"
	case models.MediaTypeManga:
		return "Manga"
	case models.MediaTypeGame:
		return "Game"
	case models.MediaTypeOther:
		return "Other"
	default:
		return ""
	}
}

func isNonAniListType(mediaType string) bool {
	mt := strings.ToUpper(strings.TrimSpace(mediaType))
	return mt == models.MediaTypeGame || mt == models.MediaTypeOther
}
