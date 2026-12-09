package commands

import (
	"context"
	"errors"
	"fmt"

	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/internal/store"
	"github.com/flantig/AniDay2/submitapi"
)

// too_large has one message per cause: the upload itself, an animation over
// the frame or pixel caps, and a conversion whose output grew past 8 MB.
const (
	msgTooLarge       = "Image is too large (maximum allowed size is 8 MB)."
	msgAnimTooLarge   = "Animations must be at most 4 MP (4096 px per side), 300 frames, and 150M total pixels."
	msgOutputTooLarge = "Converted GIF is over 8 MB; try a shorter or smaller animation."
)

// submitMessage is the single source of user-facing submit text, shared by
// Discord /submit and the web. dayLabel fills StatusOK and StatusDuplicate,
// and id fills StatusOK. Unknown statuses get the StatusError text.
func submitMessage(status, dayLabel string, id int64) string {
	switch status {
	case submitapi.StatusOK:
		return fmt.Sprintf("Thanks! Your submission (#%d) for %s has been queued for moderator review.", id, dayLabel)
	case submitapi.StatusDisabled:
		return "Community submissions are currently disabled."
	case submitapi.StatusInvalidDate:
		return "Invalid calendar date."
	case submitapi.StatusInvalidImage:
		return "Could not decode image. Please upload a valid PNG, JPEG, GIF, or WebP file."
	case submitapi.StatusUnsupportedImage:
		return "Animated WebP isn't supported; please upload a still image."
	case submitapi.StatusTooLarge:
		return msgTooLarge
	case submitapi.StatusAccountTooNew:
		return fmt.Sprintf("Your Discord account must be at least %d months old to submit images.", minAccountMonths)
	case submitapi.StatusDailyLimit:
		return "You can submit one image per day and have already used today's. Please try again tomorrow."
	case submitapi.StatusDuplicate:
		return fmt.Sprintf("Thanks for the submission! We really appreciate it, though this image already exists for %s.", dayLabel)
	case submitapi.StatusQueueFull:
		return fmt.Sprintf("The moderation queue is currently full (%d pending submissions). Please try again later.", maxGlobalPending)
	case submitapi.StatusUserPendingLimit:
		return fmt.Sprintf("You already have %d submissions awaiting review. Please wait for them to be reviewed first.", maxUserPending)
	case submitapi.StatusTooManyAttempts:
		return fmt.Sprintf("Too many of your submissions failed in the last hour (limit %d). Please try again later.", maxFailedAttempts)
	case submitapi.StatusBusy:
		return "The bot is busy processing another image. Please try again in a moment."
	default:
		return "Failed to send your submission for review. Please try again."
	}
}

// reject builds a non-OK Result carrying status and its canonical message.
func reject(status, dayLabel string) submitapi.Result {
	return submitapi.Result{
		Status:   status,
		Message:  submitMessage(status, dayLabel, 0),
		DayLabel: dayLabel,
	}
}

// mediaRejection maps a StripMetadata or AnalyzeImage error to a Result:
// animated WebP is unsupported_image, the two size causes are too_large with
// their own message, an APNG conversion cut short by its context (deadline
// or shutdown) is error, and anything else is invalid_image. Not busy: the
// upload did consume decode time, so it should count as a failed attempt.
func mediaRejection(err error, dayLabel string) submitapi.Result {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return reject(submitapi.StatusError, dayLabel)
	case errors.Is(err, media.ErrAnimatedWebP):
		return reject(submitapi.StatusUnsupportedImage, dayLabel)
	case errors.Is(err, media.ErrAnimationTooLarge):
		res := reject(submitapi.StatusTooLarge, dayLabel)
		res.Message = msgAnimTooLarge
		return res
	case errors.Is(err, media.ErrOutputTooLarge):
		res := reject(submitapi.StatusTooLarge, dayLabel)
		res.Message = msgOutputTooLarge
		return res
	default:
		return reject(submitapi.StatusInvalidImage, dayLabel)
	}
}

// createSubmissionStatus maps a CreateSubmission error to its status. A
// pending-duplicate race reads as a duplicate; unknown errors are StatusError.
func createSubmissionStatus(err error) string {
	switch {
	case errors.Is(err, store.ErrDailyLimit):
		return submitapi.StatusDailyLimit
	case errors.Is(err, store.ErrPendingQueueFull):
		return submitapi.StatusQueueFull
	case errors.Is(err, store.ErrUserPendingLimit):
		return submitapi.StatusUserPendingLimit
	case errors.Is(err, store.ErrDuplicatePending):
		return submitapi.StatusDuplicate
	default:
		return submitapi.StatusError
	}
}
