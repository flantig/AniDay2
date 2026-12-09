package commands

import (
	"context"
	"errors"
	"fmt"
	"path"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

// handleApprove promotes a pending submission to the live entries table and
// <dataDir>/images after checking fixed and weekday-recurring day duplicates.
// Rolls back newly created finalKey on DB failure, cleans pending bytes after
// commit, and DMs the submitter best-effort last.
func (h *Handler) handleApprove(s *discordgo.Session, i *discordgo.InteractionCreate, subID int64) {
	if err := deferEphemeral(s, i); err != nil {
		h.logf("approve defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	sub, err := h.DB.GetSubmission(ctx, subID)
	if err != nil {
		h.logf("approve load sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to load submission.")
		return
	}
	if sub == nil || sub.Status != models.SubmissionStatusPending {
		h.editText(s, i, "This submission is no longer pending.")
		return
	}

	entries, err := h.DB.ListPotentialDuplicatesForDay(ctx, sub.DayKey)
	if err != nil {
		h.logf("approve list entries sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to verify duplicates. Please try again.")
		return
	}
	if hasDuplicateInEntries(sub.SHA256, sub.PHash, entries) {
		h.editText(
			s,
			i,
			fmt.Sprintf(
				"Cannot approve: a matching image already exists in entries for %s.",
				helpers.FormatDayLabel(sub.DayKey),
			),
		)
		return
	}

	data, err := h.Blobs.ReadPending(ctx, sub.PendingKey)
	if err != nil {
		h.logf("approve read pending sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to read staged image file.")
		return
	}

	finalKey, err := store.BuildImageKey(sub.Month, sub.Day, sub.SHA256, path.Ext(sub.PendingKey))
	if err != nil {
		h.logf("approve build image key sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to build final image storage key.")
		return
	}

	created, err := h.Blobs.Put(ctx, finalKey, data)
	if err != nil {
		h.logf("approve write image sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to save image to storage.")
		return
	}

	entryID, pendingKey, err := h.DB.ApproveSubmission(ctx, sub.ID, finalKey)
	if err != nil {
		if created && h.canRollbackFinalBlob(ctx, sub.ID) {
			if delErr := h.Blobs.Delete(ctx, finalKey); delErr != nil {
				h.logf("approve rollback delete %q failed: %v", finalKey, delErr)
			}
		}
		if errors.Is(err, store.ErrSubmissionNotPending) {
			h.editText(s, i, "This submission was already decided.")
			return
		}
		h.logf("approve db commit sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to approve submission in database.")
		return
	}

	if pendingKey != "" {
		if delErr := h.Blobs.DeletePending(ctx, pendingKey); delErr != nil {
			h.logf("approve delete pending %q failed: %v", pendingKey, delErr)
		}
	}

	sub.Status = models.SubmissionStatusApproved
	note := fmt.Sprintf("Approved as entry #%d by %s.", entryID, interactionActorLabel(i))
	replyMsg := fmt.Sprintf("Approved submission #%d as entry #%d.", sub.ID, entryID)
	if h.Blobs.UsesPublicURL() {
		syncNote := fmt.Sprintf("Saved locally to %s; sync to R2 before serving via CDN.", finalKey)
		note += "\n" + syncNote
		replyMsg += " " + syncNote
	}

	h.updateReviewCard(s, i, *sub, note, true)
	h.editText(s, i, replyMsg)
	h.notifySubmitter(s, *sub, true)
}

// canRollbackFinalBlob prevents deleting finalKey if a racing approver
// committed the submission to approved while this request was staging the blob.
func (h *Handler) canRollbackFinalBlob(ctx context.Context, subID int64) bool {
	cur, err := h.DB.GetSubmission(ctx, subID)
	if err != nil || cur == nil {
		return false
	}

	return cur.Status != models.SubmissionStatusApproved
}
