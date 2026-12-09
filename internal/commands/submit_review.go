package commands

import (
	"context"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const reviewModalLoadTimeout = 2 * time.Second

// HandleReviewButton handles moderation clicks on sub:<action>:<id> buttons.
// Edit/Synopsis buttons never defer so they can open a modal inside Discord's
// 3-second deadline; Approve/Reject defer ephemerally and update the review card
// in place without clearing its staged image attachment.
func (h *Handler) HandleReviewButton(s *discordgo.Session, i *discordgo.InteractionCreate) {
	state, ok := helpers.ParseReviewButtonID(i.MessageComponentData().CustomID)
	if !ok {
		return
	}

	if !h.isAuthorizedReviewer(s, i) {
		h.replyEphemeral(s, i, "You do not have permission to moderate submissions here.")
		return
	}

	switch state.Action {
	case helpers.ReviewActionEdit:
		h.openReviewModal(s, i, state.SubmissionID, false)
	case helpers.ReviewActionSynopsis:
		h.openReviewModal(s, i, state.SubmissionID, true)
	case helpers.ReviewActionApprove:
		h.handleApprove(s, i, state.SubmissionID)
	case helpers.ReviewActionReject:
		h.handleReject(s, i, state.SubmissionID)
	}
}

// openReviewModal loads a pending submission with a tight 2-second timeout and
// opens either the details or synopsis modal directly (never deferred).
func (h *Handler) openReviewModal(
	s *discordgo.Session,
	i *discordgo.InteractionCreate,
	subID int64,
	synopsis bool,
) {
	ctx, cancel := context.WithTimeout(context.Background(), reviewModalLoadTimeout)
	defer cancel()

	sub, err := h.DB.GetSubmission(ctx, subID)
	if err != nil {
		h.logf("review modal load sub=%d failed: %v", subID, err)
		h.replyEphemeral(s, i, "Failed to load submission.")
		return
	}
	if sub == nil || sub.Status != models.SubmissionStatusPending {
		h.replyEphemeral(s, i, "This submission is no longer pending.")
		return
	}

	var data *discordgo.InteractionResponseData
	if synopsis {
		data = buildSynopsisModal(*sub)
	} else {
		data = buildDetailsModal(*sub)
	}

	err = s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseModal,
		Data: data,
	})
	if err != nil {
		h.logf("review open modal sub=%d failed: %v", subID, err)
	}
}

// handleApprove promotes a pending submission to the live entries table and
// <dataDir>/images. If ApproveSubmission fails after a newly created blob write,
// rolls back finalKey (never deleting pre-existing live files); staged pending
// bytes are deleted only after the DB transaction commits. The submitter is
// DMed last, best effort, after the moderator has their reply.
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

	entries, err := h.DB.ListByDayKey(ctx, sub.DayKey, true)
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

// handleReject atomically transitions a pending submission to rejected, deletes
// staged pending bytes (logging cleanup errors without reverting SQLite),
// disables the review card buttons with a rejection note, then DMs the
// submitter (best effort, after the moderator has their reply).
func (h *Handler) handleReject(s *discordgo.Session, i *discordgo.InteractionCreate, subID int64) {
	if err := deferEphemeral(s, i); err != nil {
		h.logf("reject defer failed: %v", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), interactionTimeout)
	defer cancel()

	pendingKey, err := h.DB.RejectSubmission(ctx, subID)
	if err != nil {
		if errors.Is(err, store.ErrSubmissionNotPending) {
			h.editText(s, i, "This submission was already decided.")
			return
		}
		h.logf("reject db sub=%d failed: %v", subID, err)
		h.editText(s, i, "Failed to reject submission.")
		return
	}

	if pendingKey != "" {
		if delErr := h.Blobs.DeletePending(ctx, pendingKey); delErr != nil {
			h.logf("reject delete pending %q failed: %v", pendingKey, delErr)
		}
	}

	sub, err := h.DB.GetSubmission(ctx, subID)
	if err != nil || sub == nil {
		h.editText(s, i, fmt.Sprintf("Rejected submission #%d.", subID))
		return
	}

	note := fmt.Sprintf("Rejected by %s.", interactionActorLabel(i))
	h.updateReviewCard(s, i, *sub, note, true)
	h.editText(s, i, fmt.Sprintf("Rejected submission #%d.", subID))
	h.notifySubmitter(s, *sub, false)
}
