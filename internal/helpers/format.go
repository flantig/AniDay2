package helpers

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/flantig/AniDay2/internal/models"
)

const (
	maxSynopsisRunes = 1016
	maxCreditRunes   = 64
	redditBaseURL    = "https://www.reddit.com"
)

var (
	htmlBreakRe   = regexp.MustCompile(`(?i)<\s*br\s*/?\s*>`)
	htmlTagRe     = regexp.MustCompile(`<[^>]+>`)
	blankLineRe   = regexp.MustCompile(`\n{3,}`)
	inlineSpaceRe = regexp.MustCompile(`\s+`)
	creditEscaper = strings.NewReplacer(
		`\`, `\\`,
		`*`, `\*`,
		`_`, `\_`,
		`~`, `\~`,
		"`", "\\`",
		`|`, `\|`,
		`[`, `\[`,
		`]`, `\]`,
		`(`, `\(`,
		`)`, `\)`,
		`<`, `\<`,
		`>`, `\>`,
		`@`, "@\u200b",
	)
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

// formatLinks joins non-empty AniList links, Reddit links, and community
// submitter credits with " | ". Community credits sanitize markdown and
// Discord mentions so untrusted usernames cannot inject formatting or pings.
func formatLinks(entry models.Entry) string {
	var parts []string

	if url := strings.TrimSpace(entry.AniListURL); url != "" {
		parts = append(parts, fmt.Sprintf("[AniList](%s)", url))
	}

	if reddit := resolveRedditURL(entry.SourcePermalink); reddit != "" {
		label := "Reddit"
		if author := sanitizeCredit(entry.SourceAuthor); author != "" {
			label = fmt.Sprintf("Reddit (u/%s)", author)
		}
		parts = append(parts, fmt.Sprintf("[%s](%s)", label, reddit))
	}

	if entry.Method == models.MethodCommunity {
		if credit := sanitizeCredit(entry.SourceAuthor); credit != "" {
			parts = append(parts, fmt.Sprintf("Submitted by %s", credit))
		}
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

// sanitizeCredit collapses whitespace, clamps length, escapes Discord markdown
// characters, and inserts a zero-width space after "@" so untrusted usernames
// cannot trigger mentions (@everyone, @here, <@id>) or inject markdown links.
func sanitizeCredit(raw string) string {
	collapsed := strings.TrimSpace(inlineSpaceRe.ReplaceAllString(raw, " "))
	if collapsed == "" {
		return ""
	}

	clamped := TruncateRunes(collapsed, maxCreditRunes)
	return creditEscaper.Replace(clamped)
}

// TruncateRunes truncates s to at most max UTF-8 runes without splitting
// multi-byte characters, appending "..." when max > 3 and truncation occurs.
// Callers must pass max >= 0.
func TruncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}

	if max <= 3 {
		return string([]rune(s)[:max])
	}

	return string([]rune(s)[:max-3]) + "..."
}
