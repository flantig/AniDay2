package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/flantig/AniDay2/submitapi"
)

var (
	ErrInvalidImage        = errors.New("media: malformed or unrecognized image")
	ErrAnimatedWebP        = errors.New("media: animated WebP is not supported")
	ErrAnimationTooLarge   = errors.New("media: animation exceeds size, frame or pixel limits")
	ErrOutputTooLarge      = errors.New("media: processed image exceeds the upload size limit")
	errTruncated           = fmt.Errorf("%w: truncated data", ErrInvalidImage)
	jpegMagic              = []byte{0xFF, 0xD8, 0xFF}
	gif87Magic, gif89Magic = []byte("GIF87a"), []byte("GIF89a")
)

// StripMetadata normalizes uploaded bytes before hashing, dispatching on magic
// bytes. JPEG, PNG and WebP keep only decoding and colour data plus a minimal
// EXIF Orientation; GIF drops comments and app extensions other than an ICC
// profile, and loops forever.
// APNG with 2+ frames is fully decoded and re-encoded as a looping GIF, the
// only branch that touches pixels, so callers should hold the decode
// semaphore. Only that branch watches ctx, once per frame and pass, and
// returns ctx.Err() when it ends. Output over submitapi.MaxImageBytes
// returns ErrOutputTooLarge.
func StripMetadata(ctx context.Context, data []byte) ([]byte, error) {
	var (
		out []byte
		err error
	)

	switch {
	case bytes.HasPrefix(data, jpegMagic):
		out, err = stripJPEG(data)
	case bytes.HasPrefix(data, []byte(pngSignature)):
		out, err = stripPNG(ctx, data)
	case bytes.HasPrefix(data, gif87Magic), bytes.HasPrefix(data, gif89Magic):
		out, err = stripGIF(data)
	case isWebP(data):
		out, err = stripWebP(data)
	default:
		return nil, fmt.Errorf("%w: unknown format", ErrInvalidImage)
	}

	if err != nil {
		return nil, err
	}
	if len(out) > submitapi.MaxImageBytes {
		return nil, ErrOutputTooLarge
	}

	return out, nil
}

// checkAnimLimits enforces the submitapi animation caps from header values
// alone, before any pixel is decoded. Fewer than 2 frames is a still image
// and is left to the still-image limits in AnalyzeImage.
func checkAnimLimits(width, height, frames int) error {
	if frames < 2 {
		return nil
	}

	pixels := int64(width) * int64(height)
	if width > submitapi.MaxAnimSide ||
		height > submitapi.MaxAnimSide ||
		pixels > submitapi.MaxAnimPixels ||
		frames > submitapi.MaxAnimFrames ||
		pixels*int64(frames) > submitapi.MaxAnimTotalPixels {
		return fmt.Errorf("%w: %dx%d with %d frames", ErrAnimationTooLarge, width, height, frames)
	}

	return nil
}
