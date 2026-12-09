package commands

import (
	"context"
	"strings"
	"time"

	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/submitapi"
)

const (
	maxGlobalPending = 100
	maxUserPending   = 5
	submitTimeout    = 45 * time.Second
	cleanupTimeout   = 5 * time.Second
)

// MaxSubmitDuration bounds one SubmitImage call: everything, decode wait
// included, runs under submitTimeout, and a failed post then rolls back on a
// fresh cleanupTimeout context. Graceful shutdown must wait at least this.
const MaxSubmitDuration = submitTimeout + cleanupTimeout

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
	AniListID     int
	NSFW          bool
}

// SubmitImage runs every submit rule for both paths and returns exactly one
// Result. Order: admission checks, strip/analyze under the decode semaphore,
// dedupe, AniList enrichment (pinned ID first, skipped completely for GAME and
// OTHER), and queueing on WithoutCancel(parent) with a 45s timeout. On return,
// a costly failure is recorded in h.attempts, which checkSubmitter consults.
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

	h.enrichSubmission(ctx, &sub, in.AniListID, in.NSFW)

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

// checkSubmitter runs per-submitter checks without image decoding: account age,
// failed-attempt window, and local-midnight daily limit pre-check. handleSubmit
// runs it before downloading; CreateSubmission stays the authoritative check.
func (h *Handler) checkSubmitter(
	ctx context.Context,
	submitterID string,
	now time.Time,
	dayLabel string,
) (string, submitapi.Result) {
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
