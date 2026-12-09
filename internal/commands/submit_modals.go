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

// applyDetailsModal validates date/media/NSFW edits, re-checks duplicates on
// date changes, clears stale AniList fields when switching MediaType to GAME,
// OTHER, or UNKNOWN, and only queries AniList for ANIME/MANGA changes.
func (h *Handler) applyDetailsModal(
	ctx context.Context,
	sub *models.Submission,
	vals map[string]string,
) error {
	rawDate := strings.TrimSpace(vals["date"])
	if rawDate == "" {
		return errors.New("Date is required.")
	}
	dayKey, _, err := helpers.ParseUserDate(rawDate, h.nowLocal())
	if err != nil {
		return err
	}
	month, day, ok := helpers.ParseDayKey(dayKey)
	if !ok {
		return errors.New("Invalid calendar date.")
	}
	if dayKey != sub.DayKey {
		if err := h.checkDateChangeDuplicates(ctx, dayKey, helpers.FormatDayLabel(dayKey), sub); err != nil {
			return err
		}
	}

	newAniListID, err := parseOptionalIntField(vals["anilist_id"], "AniList ID")
	if err != nil {
		return err
	}
	newMediaType, ok := NormalizeMediaType(vals["media_type"])
	if !ok {
		return errors.New("Media Type must be ANIME, MANGA, GAME, OTHER, or UNKNOWN.")
	}
	modalNSFW, err := parseYesNoField(vals["nsfw"], sub.IsNSFW)
	if err != nil {
		return err
	}

	newTitle := strings.TrimSpace(vals["title"])
	idChanged := newAniListID != sub.AniListID
	titleChanged := !strings.EqualFold(newTitle, strings.TrimSpace(sub.Title))
	typeChanged := newMediaType != sub.MediaType

	sub.Month, sub.Day, sub.DayKey = month, day, dayKey
	if !idChanged && !titleChanged && !typeChanged {
		sub.IsNSFW = modalNSFW
		return nil
	}

	if typeChanged && (isNonAniListMediaType(newMediaType) || (newMediaType == models.MediaTypeUnknown && (!idChanged || newAniListID == 0))) {
		clearAniListMetadata(sub)
		sub.Title, sub.MediaType, sub.IsNSFW = newTitle, newMediaType, modalNSFW
		return nil
	}
	if idChanged && !isNonAniListMediaType(newMediaType) {
		return h.applyAniListIDChange(ctx, sub, newAniListID, newTitle, newMediaType, modalNSFW)
	}

	sub.Title, sub.MediaType, sub.IsNSFW = newTitle, newMediaType, modalNSFW
	if newTitle != "" && h.AniList != nil && !isNonAniListMediaType(newMediaType) {
		if found, err := h.lookupAniListByTitle(ctx, newTitle, newMediaType); err != nil {
			h.logf("modal anilist title lookup failed for %q: %v", newTitle, err)
		} else if found != nil {
			applyAniListMetadata(sub, found, modalNSFW)
		}
	}

	return nil
}
