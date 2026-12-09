package commands

import (
	"context"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

const orphanAge = 10 * time.Minute

// queueSubmission inserts the row (the authoritative daily, global and
// per-user check), stages the bytes, posts the review card and records its
// message ID. If any step after the insert fails, the row and staged file are
// removed on a fresh context so a failed post never consumes the day's slot.
func (h *Handler) queueSubmission(
	ctx context.Context,
	sub models.Submission,
	img []byte,
	info media.ImageInfo,
	dayLabel string,
) submitapi.Result {
	pendingKey, err := buildUniquePendingKey(info.SHA256, info.Ext)
	if err != nil {
		h.logf("submit build pending key failed: %v", err)
		return reject(submitapi.StatusError, dayLabel)
	}
	sub.PendingKey, sub.SHA256, sub.PHash = pendingKey, info.SHA256, info.PHashHex
	sub.Width, sub.Height = info.Width, info.Height

	subID, err := h.DB.CreateSubmission(ctx, &sub, maxGlobalPending, maxUserPending)
	if err != nil {
		status := createSubmissionStatus(err)
		if status == submitapi.StatusError {
			h.logf("submit create row failed: %v", err)
		}
		return reject(status, dayLabel)
	}

	if err := h.Blobs.PutPending(ctx, sub.PendingKey, img); err != nil {
		h.logf("submit stage image failed sub=%d: %v", subID, err)
		h.rollbackSubmission(subID, "")
		return reject(submitapi.StatusError, dayLabel)
	}

	reviewCh := strings.TrimSpace(h.ReviewChannelID)
	msg, err := h.ReviewPoster(reviewCh, reviewCardMessage(sub, img, info.ContentType))
	if err != nil {
		h.logf("submit post review card failed sub=%d: %v", subID, err)
		h.rollbackSubmission(subID, sub.PendingKey)
		return reject(submitapi.StatusError, dayLabel)
	}

	if !h.recordReviewCard(ctx, subID, reviewCh, msg.ID) {
		h.rollbackSubmission(subID, sub.PendingKey)
		return reject(submitapi.StatusError, dayLabel)
	}

	return submitapi.Result{
		Status:       submitapi.StatusOK,
		Message:      submitMessage(submitapi.StatusOK, dayLabel, subID),
		DayLabel:     dayLabel,
		SubmissionID: subID,
	}
}

// recordReviewCard saves the posted card's message ID, retrying once on a
// fresh cleanupTimeout context because ctx may have just expired. If both
// tries fail it deletes the card (best effort, when ReviewDeleter is set) and
// returns false so the caller rolls back the row and file.
func (h *Handler) recordReviewCard(ctx context.Context, subID int64, channelID, messageID string) bool {
	err := h.DB.SetSubmissionReviewMessage(ctx, subID, channelID, messageID)
	if err == nil {
		return true
	}
	h.logf("submit save review message id failed sub=%d, retrying: %v", subID, err)

	retryCtx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err = h.DB.SetSubmissionReviewMessage(retryCtx, subID, channelID, messageID); err == nil {
		return true
	}
	h.logf("submit save review message id retry failed sub=%d, removing card: %v", subID, err)

	if h.ReviewDeleter != nil {
		if err := h.ReviewDeleter(channelID, messageID); err != nil {
			h.logf("submit delete review card failed sub=%d: %v", subID, err)
		}
	}

	return false
}

// rollbackSubmission deletes a staged file (when pendingKey is set) and the
// row on a fresh cleanupTimeout context, independent of the request context.
func (h *Handler) rollbackSubmission(subID int64, pendingKey string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()

	if pendingKey != "" {
		if err := h.Blobs.DeletePending(ctx, pendingKey); err != nil {
			h.logf("submit rollback delete pending %q failed: %v", pendingKey, err)
		}
	}
	if err := h.DB.DeleteSubmission(ctx, subID); err != nil {
		h.logf("submit rollback delete sub=%d failed: %v", subID, err)
	}
}

// SweepOrphanedSubmissions runs once at startup, before any submit can be in
// flight, deleting pending rows older than orphanAge that never recorded a
// review card and removing their staged files.
func (h *Handler) SweepOrphanedSubmissions(ctx context.Context) (int, error) {
	keys, err := h.DB.DeleteOrphanedPending(ctx, h.nowLocal().Add(-orphanAge))
	if err != nil {
		return 0, err
	}

	for _, key := range keys {
		if err := h.Blobs.DeletePending(ctx, key); err != nil {
			h.logf("orphan sweep delete pending %q failed: %v", key, err)
		}
	}
	h.logf("orphan sweep removed %d pending submissions without a review card", len(keys))

	return len(keys), nil
}
