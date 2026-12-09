package intapi

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

const variantGlitch = "glitch"

// toEntryItem maps an archive entry to its public wire DTO, never copying
// submitter or Reddit provenance. Glitch variants mask every detail with "???"
// and GAME/OTHER entries never expose AniList links or covers.
func toEntryItem(entry models.Entry) submitapi.EntryItem {
	item := submitapi.EntryItem{
		ID:        entry.ID,
		Day:       entry.DayKey,
		Title:     entry.Title,
		Name:      cleanEntryName(entry.Title),
		MediaType: entry.MediaType,
		Width:     entry.Width,
		Height:    entry.Height,
		NSFW:      entry.IsNSFW,
		Variant:   entry.Variant,
	}
	if entry.Variant == variantGlitch {
		item.Synopsis = "???"
		item.Info = [][2]string{{"Genre", "???"}, {"Rating", "???"}, {"Chapters", "???"}}
		return item
	}

	nonAniList := strings.EqualFold(entry.MediaType, models.MediaTypeGame) ||
		strings.EqualFold(entry.MediaType, models.MediaTypeOther)
	item.Synopsis = anilist.CleanDescription(entry.Description)
	item.Info = buildEntryInfo(entry)
	if !nonAniList {
		item.AniList = strings.TrimSpace(entry.AniListURL)
		item.AniListID = entry.AniListID
		item.HasCover = entry.AniListID > 0
	}

	return item
}

// buildEntryInfo emits the ordered key/value rows: Type (GAME/OTHER only), up
// to 3 genres, rating, then manga chapters or episode count when known.
func buildEntryInfo(entry models.Entry) [][2]string {
	info := make([][2]string, 0, 4)
	switch strings.ToUpper(strings.TrimSpace(entry.MediaType)) {
	case models.MediaTypeGame:
		info = append(info, [2]string{"Type", "Game"})
	case models.MediaTypeOther:
		info = append(info, [2]string{"Type", "Other"})
	}

	var genres []string
	for _, g := range entry.Genres {
		if g = strings.TrimSpace(g); g != "" {
			genres = append(genres, g)
			if len(genres) == 3 {
				break
			}
		}
	}
	if len(genres) > 0 {
		info = append(info, [2]string{"Genre", strings.Join(genres, ", ")})
	}
	if score := strings.TrimSpace(entry.Score); score != "" {
		info = append(info, [2]string{"Rating", score})
	}

	switch {
	case strings.EqualFold(entry.MediaType, models.MediaTypeManga) && entry.Chapters > 0:
		info = append(info, [2]string{"Chapters", strconv.Itoa(entry.Chapters)})
	case entry.Episodes > 0:
		info = append(info, [2]string{"Episodes", strconv.Itoa(entry.Episodes)})
	}

	return info
}

// cleanEntryName strips combining marks (unicode.Mn) so Zalgo titles get a
// readable Name, falling back to the raw title when nothing else remains.
func cleanEntryName(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	for _, r := range title {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	if clean := strings.TrimSpace(b.String()); clean != "" {
		return clean
	}

	return title
}
