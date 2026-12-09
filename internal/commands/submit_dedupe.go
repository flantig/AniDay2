package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
)

const maxPHashHamming = 8

// matchesMediaHash reports whether two media items match on exact SHA-256
// (case-insensitive) or perceptual dHash Hamming distance <= 8. Malformed or
// legacy non-16-char pHashes are safely skipped rather than failing dedupe.
func matchesMediaHash(shaA, phashA, shaB, phashB string) bool {
	if shaA != "" && shaB != "" && strings.EqualFold(shaA, shaB) {
		return true
	}

	if phashA != "" && phashB != "" {
		if dist, err := media.HammingHex(phashA, phashB); err == nil && dist <= maxPHashHamming {
			return true
		}
	}

	return false
}

func hasDuplicateInEntries(sha, phash string, entries []models.Entry) bool {
	for _, entry := range entries {
		if matchesMediaHash(sha, phash, entry.SHA256, entry.PHash) {
			return true
		}
	}

	return false
}

// hasDuplicateInPending checks pending rows for a matching SHA-256 or pHash.
// Pass excludeID > 0 to skip the current submission during date-change edits.
func hasDuplicateInPending(sha, phash string, pending []models.Submission, excludeID int64) bool {
	for _, sub := range pending {
		if excludeID > 0 && sub.ID == excludeID {
			continue
		}
		if matchesMediaHash(sha, phash, sub.SHA256, sub.PHash) {
			return true
		}
	}

	return false
}

// isDuplicateForDay checks fixed and weekday-recurring live entries (including
// NSFW, year-independent) plus pending rows for dayKey against SHA-256/dHash.
func (h *Handler) isDuplicateForDay(ctx context.Context, dayKey, sha, phash string) (bool, error) {
	entries, err := h.DB.ListPotentialDuplicatesForDay(ctx, dayKey)
	if err != nil {
		return false, err
	}
	if hasDuplicateInEntries(sha, phash, entries) {
		return true, nil
	}

	pending, err := h.DB.ListPendingByDayKey(ctx, dayKey)
	if err != nil {
		return false, err
	}

	return hasDuplicateInPending(sha, phash, pending, 0), nil
}

// checkDateChangeDuplicates verifies that moving sub to dayKey will not collide
// with fixed or weekday-recurring live entries or other pending rows.
func (h *Handler) checkDateChangeDuplicates(
	ctx context.Context,
	dayKey string,
	dayLabel string,
	sub *models.Submission,
) error {
	entries, err := h.DB.ListPotentialDuplicatesForDay(ctx, dayKey)
	if err != nil {
		return errors.New("Failed to check duplicates for the new date.")
	}
	if hasDuplicateInEntries(sub.SHA256, sub.PHash, entries) {
		return fmt.Errorf("Cannot move submission to %s: a matching image already exists in entries.", dayLabel)
	}

	pending, err := h.DB.ListPendingByDayKey(ctx, dayKey)
	if err != nil {
		return errors.New("Failed to check pending duplicates for the new date.")
	}
	if hasDuplicateInPending(sub.SHA256, sub.PHash, pending, sub.ID) {
		return fmt.Errorf("Cannot move submission to %s: a matching pending submission already exists.", dayLabel)
	}

	return nil
}

func duplicateSubmissionReply(dayLabel string) string {
	return fmt.Sprintf(
		"Thanks for the submission! We really appreciate it, though this image already exists for %s.",
		dayLabel,
	)
}
