package commands

import (
	"context"
	"time"

	"github.com/flantig/AniDay2/internal/media"
	"github.com/flantig/AniDay2/submitapi"
)

const decodeWaitTimeout = 20 * time.Second

// decodeSlots is the process-wide decode semaphore (size 1): metadata
// stripping, APNG to GIF conversion and image analysis are the only
// CPU and memory heavy steps, so at most one submission runs them at a time.
var decodeSlots = make(chan struct{}, 1)

// processImage holds the decode semaphore across StripMetadata (which may
// convert APNG to GIF) and AnalyzeImage, and releases it before any network
// or DB work. A slot not freed within decodeWaitTimeout returns StatusBusy.
func (h *Handler) processImage(
	ctx context.Context,
	raw []byte,
	dayLabel string,
) ([]byte, media.ImageInfo, submitapi.Result) {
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
