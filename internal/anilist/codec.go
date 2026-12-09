package anilist

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

var (
	reBreakTag     = regexp.MustCompile(`(?i)<br\s*/?>|</p>`)
	reHTMLTag      = regexp.MustCompile(`<[^>]+>`)
	reExcessBreaks = regexp.MustCompile(`\n{3,}`)
)

type graphQLResponse struct {
	Data struct {
		Media *wireMedia `json:"Media"`
		Page  *struct {
			Media []wireMedia `json:"media"`
		} `json:"Page"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
		Status  int    `json:"status"`
	} `json:"errors"`
}

type wireMedia struct {
	ID           int      `json:"id"`
	Type         string   `json:"type"`
	SiteURL      string   `json:"siteUrl"`
	IsAdult      bool     `json:"isAdult"`
	AverageScore int      `json:"averageScore"`
	Genres       []string `json:"genres"`
	Episodes     int      `json:"episodes"`
	Chapters     int      `json:"chapters"`
	Description  string   `json:"description"`
	CoverImage   struct {
		Large string `json:"large"`
	} `json:"coverImage"`
	Title struct {
		UserPreferred string `json:"userPreferred"`
		English       string `json:"english"`
		Romaji        string `json:"romaji"`
	} `json:"title"`
}

// convertWireMedia converts an AniList GraphQL Media payload into the shared
// AniListMedia model, picking title in English, UserPreferred, Romaji order
// and stripping HTML markup from the synopsis.
func convertWireMedia(w *wireMedia) *models.AniListMedia {
	title := firstNonEmpty(w.Title.English, w.Title.UserPreferred, w.Title.Romaji)

	return &models.AniListMedia{
		ID:           w.ID,
		Title:        title,
		MediaType:    normalizeMediaType(w.Type),
		SiteURL:      strings.TrimSpace(w.SiteURL),
		Description:  CleanDescription(w.Description),
		AverageScore: w.AverageScore,
		Genres:       w.Genres,
		Episodes:     w.Episodes,
		Chapters:     w.Chapters,
		IsAdult:      w.IsAdult,
		CoverURL:     strings.TrimSpace(w.CoverImage.Large),
	}
}

// CleanDescription strips HTML tags and entities from an AniList synopsis,
// converts <br> and </p> into newlines, trims per-line whitespace, and
// collapses runs of 3+ newlines into a single blank line.
func CleanDescription(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = reBreakTag.ReplaceAllString(s, "\n")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	s = strings.Join(lines, "\n")
	s = reExcessBreaks.ReplaceAllString(s, "\n\n")

	return strings.TrimSpace(s)
}

func idCacheKey(id int) string {
	return fmt.Sprintf("id:%d", id)
}

func titleCacheKey(mediaType, title string) string {
	return fmt.Sprintf("title:%s:%s", mediaType, strings.ToLower(strings.TrimSpace(title)))
}

func normalizeMediaType(mt string) string {
	switch strings.ToUpper(strings.TrimSpace(mt)) {
	case models.MediaTypeAnime:
		return models.MediaTypeAnime
	case models.MediaTypeManga:
		return models.MediaTypeManga
	default:
		return models.MediaTypeUnknown
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}

	return ""
}
