package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

// HandleModalSubmit processes submodal:<details|synopsis>:<id> submissions.
// Re-verifies reviewer permissions and channel before updating pending metadata
// and refreshing the review card in place (preserving its staged image).
func (h *Handler) HandleModalSubmit(s *discordgo.Session, i *discordgo.InteractionCreate) {
	kind, subID, ok := parseModalID(i.ModalSubmitData().CustomID)
	if !ok {
		return
	}

	if !h.isAuthorizedReviewer(s, i) {
		h.replyEphemeral(s, i, "You do not have permission to edit submissions here.")
		return
	}

	if err := deferEphemeral(s, i); err != nil {
		h.logf("modal defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	sub, err := h.DB.GetSubmission(ctx, subID)
	if err != nil {
		h.logf("modal load sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to load submission.")
		return
	}
	if sub == nil || sub.Status != models.SubmissionStatusPending {
		h.editText(s, i, "This submission is no longer pending.")
		return
	}

	vals := extractModalValues(i.ModalSubmitData().Components)

	var applyErr error
	switch kind {
	case modalKindDetails:
		applyErr = h.applyDetailsModal(ctx, sub, vals)
	case modalKindSynopsis:
		applyErr = applySynopsisModal(sub, vals)
	default:
		return
	}
	if applyErr != nil {
		h.editText(s, i, applyErr.Error())
		return
	}

	if err := h.DB.UpdatePendingSubmission(ctx, *sub); err != nil {
		switch {
		case errors.Is(err, store.ErrDuplicatePending):
			h.editText(s, i, "Another pending submission with this image already exists for that date.")
		case errors.Is(err, store.ErrSubmissionNotPending):
			h.editText(s, i, "This submission is no longer pending.")
		default:
			h.logf("modal update sub=%d failed: %v", subID, err)
			h.editText(s, i, "Failed to save submission edits.")
		}
		return
	}

	h.updateReviewCard(s, i, *sub, "", false)
	h.editText(s, i, fmt.Sprintf("Updated submission #%d.", sub.ID))
}

// applyDetailsModal validates date/media/NSFW edits, re-checks duplicates when
// the date changes, and queries AniList only when AniList ID, Title, or Media
// Type changed so date-only or NSFW-only edits preserve manual synopsis/genres.
func (h *Handler) applyDetailsModal(
	ctx context.Context,
	sub *models.Submission,
	vals map[string]string,
) error {
	rawDate := strings.TrimSpace(vals["date"])
	if rawDate == "" {
		return errors.New("Date is required.")
	}

	dayKey, dayLabel, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		return err
	}
	month, day, err := parseDayKeyParts(dayKey)
	if err != nil {
		return errors.New("Invalid calendar date.")
	}

	if dayKey != sub.DayKey {
		if err := h.checkDateChangeDuplicates(ctx, dayKey, dayLabel, sub); err != nil {
			return err
		}
	}

	newAniListID, err := parseOptionalIntField(vals["anilist_id"], "AniList ID")
	if err != nil {
		return err
	}
	newMediaType, ok := normalizeSubmitMediaType(vals["media_type"])
	if !ok {
		return errors.New("Media Type must be ANIME, MANGA, or UNKNOWN.")
	}
	modalNSFW, err := parseYesNoField(vals["nsfw"], sub.IsNSFW)
	if err != nil {
		return err
	}

	newTitle := strings.TrimSpace(vals["title"])
	idChanged := newAniListID != sub.AniListID
	titleChanged := !strings.EqualFold(newTitle, strings.TrimSpace(sub.Title))
	typeChanged := newMediaType != sub.MediaType

	sub.Month = month
	sub.Day = day
	sub.DayKey = dayKey

	if !idChanged && !titleChanged && !typeChanged {
		sub.IsNSFW = modalNSFW
		return nil
	}

	if idChanged {
		return h.applyAniListIDChange(ctx, sub, newAniListID, newTitle, newMediaType, modalNSFW)
	}

	sub.Title = newTitle
	sub.MediaType = newMediaType
	sub.IsNSFW = modalNSFW

	if newTitle != "" && h.AniList != nil {
		found, err := h.lookupAniListByTitle(ctx, newTitle, newMediaType)
		if err != nil {
			h.logf("modal anilist title lookup failed for %q: %v", newTitle, err)
		} else if found != nil {
			applyAniListMetadata(sub, found, modalNSFW)
		}
	}

	return nil
}

// checkDateChangeDuplicates verifies that moving sub to dayKey will not collide
// with existing live entries (including NSFW) or other pending rows (excluding sub.ID).
func (h *Handler) checkDateChangeDuplicates(
	ctx context.Context,
	dayKey string,
	dayLabel string,
	sub *models.Submission,
) error {
	entries, err := h.DB.ListByDayKey(ctx, dayKey, true)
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

// applySynopsisModal writes edited synopsis, score, genres, and length fields.
// Stores length in Chapters (zeroing Episodes) for MANGA, or Episodes otherwise.
func applySynopsisModal(sub *models.Submission, vals map[string]string) error {
	length, err := parseOptionalIntField(vals["length"], "Episodes or Chapters")
	if err != nil {
		return err
	}

	sub.Description = strings.TrimSpace(vals["synopsis"])
	sub.Score = strings.TrimSpace(vals["score"])
	sub.Genres = parseCommaList(vals["genres"])

	if sub.MediaType == models.MediaTypeManga {
		sub.Chapters = length
		sub.Episodes = 0
	} else {
		sub.Episodes = length
		sub.Chapters = 0
	}

	return nil
}
