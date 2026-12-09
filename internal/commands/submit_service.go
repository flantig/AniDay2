package commands

import (
	"bytes"
	"context"
	"path"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

const (
	maxGlobalPending  = 100
	maxUserPending    = 5
	submitTimeout     = 45 * time.Second
	cleanupTimeout    = 5 * time.Second
	decodeWaitTimeout = 20 * time.Second
	orphanAge         = 10 * time.Minute
)

// MaxSubmitDuration bounds one SubmitImage call: everything, decode wait
// included, runs under submitTimeout, and a failed post then rolls back on a
// fresh cleanupTimeout context. Graceful shutdown must wait at least this.
const MaxSubmitDuration = submitTimeout + cleanupTimeout

// decodeSlots is the process-wide decode semaphore (size 1): metadata
// stripping, APNG to GIF conversion and image analysis are the only
// CPU and memory heavy steps, so at most one submission runs them at a time.
var decodeSlots = make(chan struct{}, 1)

// SubmitInput is one submission from Discord /submit or the web. Every field
// is untrusted; SubmitImage validates all of them.
type SubmitInput struct {
	DayKey        string
	Image         []byte
	SubmitterID   string
	SubmitterName string
	SourceGuildID string
	Source        string
	Title         string
	MediaType     string
	NSFW          bool
}

// ReviewPoster posts a review card to a channel. It is a closure rather than
// a session method value because ChannelMessageSendComplex is variadic.
type ReviewPoster func(channelID string, msg *discordgo.MessageSend) (*discordgo.Message, error)

// SubmitImage runs every submit rule for both paths and returns exactly one
// Result. Order: admission checks (enabled, date, account age, daily
// pre-check), then strip and analyze under the decode semaphore, then dedupe,
// AniList enrichment and queueing. It runs on WithoutCancel(parent) with a
// 45 s timeout so a dropped caller cannot abandon a half-written submission.
// On return, a costly failure is recorded against the submitter in
// h.attempts (see attemptCounted), which checkSubmitter consults.
func (h *Handler) SubmitImage(parent context.Context, in SubmitInput) (final submitapi.Result) {
	defer func() { h.attempts.record(in.SubmitterID, final.Status, h.nowLocal()) }()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), submitTimeout)
	defer cancel()

	sub, res := h.admitSubmission(ctx, in)
	if res.Status != "" {
		return res
	}
	dayLabel := helpers.FormatDayLabel(sub.DayKey)

	img, info, res := h.processImage(ctx, in.Image, dayLabel)
	if res.Status != "" {
		return res
	}

	dup, err := h.isDuplicateForDay(ctx, sub.DayKey, info.SHA256, info.PHashHex)
	if err != nil {
		h.logf("submit dedupe check failed: %v", err)
		return reject(submitapi.StatusError, dayLabel)
	}
	if dup {
		return reject(submitapi.StatusDuplicate, dayLabel)
	}

	if found, err := h.lookupAniListByTitle(ctx, sub.Title, sub.MediaType); err != nil {
		h.logf("submit anilist lookup failed for %q: %v", sub.Title, err)
	} else if found != nil {
		applyAniListMetadata(&sub, found, in.NSFW)
	}

	return h.queueSubmission(ctx, sub, img, info, dayLabel)
}

// admitSubmission runs the cheap checks that need no image work and builds
// the submission row, whose submit_day comes from checkSubmitter.
func (h *Handler) admitSubmission(ctx context.Context, in SubmitInput) (models.Submission, submitapi.Result) {
	if strings.TrimSpace(h.ReviewChannelID) == "" || h.ReviewPoster == nil {
		return models.Submission{}, reject(submitapi.StatusDisabled, "")
	}

	month, day, validDate := helpers.ParseDayKey(in.DayKey)
	if !validDate {
		return models.Submission{}, reject(submitapi.StatusInvalidDate, "")
	}
	dayLabel := helpers.FormatDayLabel(in.DayKey)

	submitDay, res := h.checkSubmitter(ctx, in.SubmitterID, h.nowLocal(), dayLabel)
	if res.Status != "" {
		return models.Submission{}, res
	}

	mediaType, ok := NormalizeMediaType(in.MediaType)
	if !ok {
		mediaType = models.MediaTypeUnknown
	}

	return models.Submission{
		Month:         month,
		Day:           day,
		DayKey:        in.DayKey,
		IsNSFW:        in.NSFW,
		SubmitterID:   in.SubmitterID,
		SubmitterName: in.SubmitterName,
		SourceGuildID: in.SourceGuildID,
		Title:         strings.TrimSpace(in.Title),
		MediaType:     mediaType,
		Source:        in.Source,
		SubmitDay:     submitDay,
	}, submitapi.Result{}
}

// checkSubmitter runs the per-submitter rules that need no image, cheapest
// first: account age, the failed-attempt limit, then the one-per-day lookup.
// submit_day is now's date in h.Location, so the daily limit rolls over at
// local midnight like the daily post, and it is returned for the new row.
// handleSubmit runs this before downloading and SubmitImage runs it again;
// CreateSubmission stays the authoritative daily check. A failed lookup is
// logged as StatusError.
func (h *Handler) checkSubmitter(ctx context.Context, submitterID string, now time.Time, dayLabel string) (string, submitapi.Result) {
	if !accountOldEnough(submitterID, now) {
		return "", reject(submitapi.StatusAccountTooNew, "")
	}
	if h.attempts.blocked(submitterID, now) {
		return "", reject(submitapi.StatusTooManyAttempts, "")
	}

	submitDay := now.Format("2006-01-02")
	taken, err := h.DB.HasSubmissionOnDay(ctx, submitterID, submitDay)
	switch {
	case err != nil:
		h.logf("submit daily limit check failed: %v", err)
		return "", reject(submitapi.StatusError, dayLabel)
	case taken:
		return "", reject(submitapi.StatusDailyLimit, dayLabel)
	}

	return submitDay, submitapi.Result{}
}

// processImage holds the decode semaphore across StripMetadata (which may
// convert APNG to GIF) and AnalyzeImage, and releases it before any network
// or DB work. A slot not freed within decodeWaitTimeout returns StatusBusy.
// If ctx ends mid-conversion the slot is freed within one frame and the
// result is StatusError (see mediaRejection).
func (h *Handler) processImage(ctx context.Context, raw []byte, dayLabel string) ([]byte, media.ImageInfo, submitapi.Result) {
	release, ok := acquireDecodeSlot(ctx)
	if !ok {
		return nil, media.ImageInfo{}, reject(submitapi.StatusBusy, dayLabel)
	}
	defer release()

	img, err := media.StripMetadata(ctx, raw)
	if err != nil {
		h.logf("submit strip metadata failed: %v", err)
		return nil, media.ImageInfo{}, mediaRejection(err, dayLabel)
	}

	info, err := media.AnalyzeImage(img)
	if err != nil {
		h.logf("submit analyze image failed: %v", err)
		return nil, media.ImageInfo{}, mediaRejection(err, dayLabel)
	}

	return img, info, submitapi.Result{}
}

// acquireDecodeSlot waits for the decode semaphore until ctx ends or
// decodeWaitTimeout passes, whichever is first. On success the caller must
// call release exactly once.
func acquireDecodeSlot(ctx context.Context) (release func(), ok bool) {
	waitCtx, cancel := context.WithTimeout(ctx, decodeWaitTimeout)
	defer cancel()

	select {
	case decodeSlots <- struct{}{}:
		return func() { <-decodeSlots }, true
	case <-waitCtx.Done():
		return nil, false
	}
}

// queueSubmission inserts the row (the authoritative daily, global and
// per-user check), stages the bytes, posts the review card and records its
// message ID (see recordReviewCard). If any step after the insert fails, the
// row and staged file are removed on a fresh context so a failed post never
// uses up the day's slot, even after ctx has expired.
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
// tries fail it deletes the card (best effort, when ReviewDeleter is set): a
// card whose row is rolled back would leave dead review buttons. Returns
// false in that case so the caller rolls back the row and file.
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
// flight. It deletes pending rows older than orphanAge that never recorded a
// review card, then their staged files (missing files are fine), and logs the
// count. A file that fails to delete is logged and does not stop the sweep.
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

// reviewCardMessage builds the moderator card with the staged image attached
// under the pending key's basename, which BuildReviewEmbed references.
func reviewCardMessage(sub models.Submission, img []byte, contentType string) *discordgo.MessageSend {
	return &discordgo.MessageSend{
		Embeds:     []*discordgo.MessageEmbed{helpers.BuildReviewEmbed(sub, "")},
		Components: []discordgo.MessageComponent{helpers.BuildReviewRow(sub.ID, false)},
		Files: []*discordgo.File{
			{
				Name:        path.Base(sub.PendingKey),
				ContentType: contentType,
				Reader:      bytes.NewReader(img),
			},
		},
	}
}
