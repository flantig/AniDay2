package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flantig/AniDay2/internal/models"
)

// NormalizeMediaType canonicalizes media_type strings to ANIME, MANGA, GAME,
// OTHER, or UNKNOWN (treating blank input as UNKNOWN) and returns ok=false on
// unrecognized values.
func NormalizeMediaType(raw string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", models.MediaTypeUnknown:
		return models.MediaTypeUnknown, true
	case models.MediaTypeAnime:
		return models.MediaTypeAnime, true
	case models.MediaTypeManga:
		return models.MediaTypeManga, true
	case models.MediaTypeGame:
		return models.MediaTypeGame, true
	case models.MediaTypeOther:
		return models.MediaTypeOther, true
	default:
		return "", false
	}
}

func isNonAniListMediaType(mediaType string) bool {
	norm, ok := NormalizeMediaType(mediaType)
	return ok && (norm == models.MediaTypeGame || norm == models.MediaTypeOther)
}

// clearAniListMetadata wipes AniList linkage and auto-populated synopsis/stats
// when a moderator switches a submission's MediaType to GAME, OTHER, or UNKNOWN.
func clearAniListMetadata(sub *models.Submission) {
	sub.AniListID = 0
	sub.AniListURL = ""
	sub.Score = ""
	sub.Episodes = 0
	sub.Chapters = 0
	sub.Genres = nil
	sub.Description = ""
}

// lookupAniListByTitle resolves title via h.AniList for ANIME, MANGA, or
// unspecified (UNKNOWN) submissions. Immediately returns (nil, nil) for GAME,
// OTHER, or invalid media types so games/cartoons never match anime adaptations.
func (h *Handler) lookupAniListByTitle(
	ctx context.Context,
	title string,
	mediaType string,
) (*models.AniListMedia, error) {
	trimmed := strings.TrimSpace(title)
	if h.AniList == nil || trimmed == "" {
		return nil, nil
	}

	norm, ok := NormalizeMediaType(mediaType)
	if !ok || norm == models.MediaTypeGame || norm == models.MediaTypeOther {
		return nil, nil
	}
	if norm == models.MediaTypeAnime || norm == models.MediaTypeManga {
		return h.AniList.LookupByTitle(ctx, trimmed, norm)
	}

	found, err := h.AniList.LookupByTitle(ctx, trimmed, models.MediaTypeAnime)
	if err != nil || found != nil {
		return found, err
	}

	return h.AniList.LookupByTitle(ctx, trimmed, models.MediaTypeManga)
}

// applyAniListMetadata copies AniList match metadata onto sub and combines
// userNSFW with m.IsAdult so adult titles cannot lose their NSFW flag on fetch.
func applyAniListMetadata(sub *models.Submission, m *models.AniListMedia, userNSFW bool) {
	if m == nil {
		return
	}

	if title := strings.TrimSpace(m.Title); title != "" {
		sub.Title = title
	}
	if mt := strings.TrimSpace(m.MediaType); mt != "" {
		sub.MediaType = mt
	}
	sub.AniListID = m.ID
	sub.AniListURL = strings.TrimSpace(m.SiteURL)
	sub.Description = strings.TrimSpace(m.Description)
	if m.AverageScore > 0 {
		sub.Score = fmt.Sprintf("%d%%", m.AverageScore)
	} else {
		sub.Score = ""
	}
	sub.Genres = append([]string(nil), m.Genres...)
	sub.Episodes = m.Episodes
	sub.Chapters = m.Chapters
	sub.IsNSFW = userNSFW || m.IsAdult
}

// applyAniListIDChange updates AniList linkage when anilist_id changes in the
// modal: 0 clears ID/URL while preserving existing synopsis/genres, whereas a
// positive ID queries AniList and merges IsNSFW via logical OR with modalNSFW.
func (h *Handler) applyAniListIDChange(
	ctx context.Context,
	sub *models.Submission,
	newID int,
	newTitle string,
	newMediaType string,
	modalNSFW bool,
) error {
	if newID == 0 {
		sub.AniListID = 0
		sub.AniListURL = ""
		sub.Title = newTitle
		sub.MediaType = newMediaType
		sub.IsNSFW = modalNSFW
		return nil
	}

	if h.AniList == nil {
		return errors.New("AniList lookup is not configured.")
	}
	found, err := h.AniList.LookupByID(ctx, newID)
	if err != nil {
		return errors.New("Failed to query AniList by ID. Please try again.")
	}
	if found == nil {
		return fmt.Errorf("No AniList entry found for ID %d.", newID)
	}

	applyAniListMetadata(sub, found, modalNSFW)
	return nil
}
