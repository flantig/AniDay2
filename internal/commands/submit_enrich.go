package commands

import (
	"context"

	"github.com/flantig/AniDay2/internal/models"
)

// enrichSubmission populates AniList metadata for ANIME, MANGA, or UNKNOWN
// submissions, consulting pinnedID via LookupByID first before falling back to
// title search. Explicit GAME and OTHER submissions force AniListID = 0 and
// skip AniList completely so non-anime titles are never overwritten.
func (h *Handler) enrichSubmission(
	ctx context.Context,
	sub *models.Submission,
	pinnedID int,
	userNSFW bool,
) {
	if isNonAniListMediaType(sub.MediaType) {
		sub.AniListID = 0
		sub.AniListURL = ""
		return
	}
	if h.AniList == nil {
		return
	}

	if pinnedID > 0 {
		found, err := h.AniList.LookupByID(ctx, pinnedID)
		if err != nil {
			h.logf("submit anilist id lookup failed for %d: %v", pinnedID, err)
		} else if found != nil {
			applyAniListMetadata(sub, found, userNSFW)
			return
		}
	}

	found, err := h.lookupAniListByTitle(ctx, sub.Title, sub.MediaType)
	if err != nil {
		h.logf("submit anilist lookup failed for %q: %v", sub.Title, err)
		return
	}
	if found != nil {
		applyAniListMetadata(sub, found, userNSFW)
	}
}
