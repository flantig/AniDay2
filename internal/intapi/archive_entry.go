package intapi

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/flantig/AniDay2/internal/anilist"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

const variantGlitch = "glitch"

// toEntryItem maps an archive entry to its public wire DTO, never copying
// submitter or Reddit provenance. Glitch variants mask every detail with "???".
// Normal entries expose curated external links with LinkLabel, AniList covers
// when AniListID > 0, and local entry-{id}.img covers otherwise.
func toEntryItem(entry models.Entry, coverDir string) submitapi.EntryItem {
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
	if rawURL := strings.TrimSpace(entry.AniListURL); rawURL != "" {
		item.AniList = rawURL
		item.LinkLabel = helpers.LinkLabel(rawURL)
	}
	if !nonAniList {
		item.AniListID = entry.AniListID
		item.HasCover = entry.AniListID > 0
	}
	if !item.HasCover && hasLocalEntryCover(coverDir, entry.ID) {
		item.HasEntryCover = true
	}

	return item
}

func hasLocalEntryCover(coverDir string, entryID int64) bool {
	if coverDir == "" || entryID <= 0 {
		return false
	}
	info, err := os.Stat(filepath.Join(coverDir, fmt.Sprintf("entry-%d.img", entryID)))

	return err == nil && info.Mode().IsRegular() && info.Size() > 0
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
