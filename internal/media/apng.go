package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"slices"

	"github.com/flantig/AniDay2/submitapi"
)

// APNG fcTL dispose_op and blend_op values.
const (
	apngDisposeNone       = 0
	apngDisposeBackground = 1
	apngDisposePrevious   = 2
	apngBlendSource       = 0
)

type apngFrame struct {
	rect    image.Rectangle
	delay   int // GIF centiseconds
	dispose byte
	blend   byte
	data    [][]byte // zlib stream pieces: IDAT payloads or fdAT payloads minus sequence number
}

type apngImage struct {
	width, height int
	ihdr          []byte     // 13-byte IHDR payload of the canvas
	shared        []pngChunk // PLTE and tRNS, needed to decode every frame
	frames        []apngFrame
}

// parseAPNG collects APNG frames from header chunks without decoding pixels.
// It returns (nil, nil) for a still PNG: no acTL before the first IDAT, or
// fewer than 2 frames, so the caller strips it as an ordinary PNG. The IDAT
// belongs to frame 0 only when an fcTL precedes it, per the APNG spec.
// Frame rectangles and the animation limits are checked before returning.
func parseAPNG(chunks []pngChunk) (*apngImage, error) {
	ihdr := chunks[0].data
	if len(ihdr) != 13 {
		return nil, fmt.Errorf("%w: bad IHDR length", ErrInvalidImage)
	}

	a := &apngImage{
		width:  int(binary.BigEndian.Uint32(ihdr[0:])),
		height: int(binary.BigEndian.Uint32(ihdr[4:])),
		ihdr:   ihdr,
	}
	animated, seenIDAT := false, false

	for _, c := range chunks {
		var err error
		switch c.typ {
		case "acTL":
			animated = animated || !seenIDAT
		case "PLTE", "tRNS":
			a.shared = append(a.shared, c)
		case "fcTL":
			if animated {
				err = a.addFrame(c.data)
			}
		case "IDAT":
			seenIDAT = true
			if len(a.frames) == 1 {
				a.frames[0].data = append(a.frames[0].data, c.data)
			}
		case "fdAT":
			if animated {
				err = a.addFdAT(c.data)
			}
		}
		if err != nil {
			return nil, err
		}
	}

	if !animated || len(a.frames) < 2 {
		return nil, nil
	}

	if err := checkAnimLimits(a.width, a.height, len(a.frames)); err != nil {
		return nil, err
	}

	return a, nil
}

// addFrame parses a 26-byte fcTL payload and appends the frame after checking
// that it is non-empty and inside the canvas. It stops at MaxAnimFrames so a
// file packed with tiny fcTL chunks cannot grow the frame list unbounded.
func (a *apngImage) addFrame(p []byte) error {
	if len(p) != 26 {
		return fmt.Errorf("%w: bad fcTL length", ErrInvalidImage)
	}

	be := binary.BigEndian
	w, h := uint64(be.Uint32(p[4:])), uint64(be.Uint32(p[8:]))
	x, y := uint64(be.Uint32(p[12:])), uint64(be.Uint32(p[16:]))
	if w == 0 || h == 0 || x+w > uint64(a.width) || y+h > uint64(a.height) {
		return fmt.Errorf("%w: fcTL frame outside canvas", ErrInvalidImage)
	}
	if len(a.frames) >= submitapi.MaxAnimFrames {
		return fmt.Errorf("%w: more than %d frames", ErrAnimationTooLarge, submitapi.MaxAnimFrames)
	}

	a.frames = append(a.frames, apngFrame{
		rect:    image.Rect(int(x), int(y), int(x+w), int(y+h)),
		delay:   gifDelay(be.Uint16(p[20:]), be.Uint16(p[22:])),
		dispose: p[24],
		blend:   p[25],
	})

	return nil
}

func (a *apngImage) addFdAT(p []byte) error {
	if len(a.frames) == 0 || len(p) < 4 {
		return fmt.Errorf("%w: fdAT without frame", ErrInvalidImage)
	}

	last := &a.frames[len(a.frames)-1]
	last.data = append(last.data, p[4:])

	return nil
}

// decodeFrame rebuilds f as a standalone PNG (IHDR resized to the frame, the
// shared PLTE/tRNS, one IDAT holding the joined zlib stream, IEND) and decodes
// it with image/png. Peak memory is the compressed copy plus one decoded frame.
func (a *apngImage) decodeFrame(f *apngFrame) (image.Image, error) {
	ihdr := slices.Clone(a.ihdr)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(f.rect.Dx()))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(f.rect.Dy()))

	buf := []byte(pngSignature)
	buf = appendPNGChunk(buf, "IHDR", ihdr)
	for _, c := range a.shared {
		buf = append(buf, c.raw...)
	}
	buf = appendPNGChunk(buf, "IDAT", bytes.Join(f.data, nil))
	buf = appendPNGChunk(buf, "IEND", nil)

	img, err := png.Decode(bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("%w: APNG frame: %v", ErrInvalidImage, err)
	}

	return img, nil
}

// gifDelay converts an fcTL delay fraction (seconds) to GIF centiseconds. A
// zero denominator means 1/100 s per the APNG spec. The result is rounded and
// clamped to [2, 65535] because browsers stretch delays of 0 or 1 to ~100 ms.
func gifDelay(num, den uint16) int {
	if den == 0 {
		den = 100
	}

	cs := (int(num)*100 + int(den)/2) / int(den)
	return min(max(cs, 2), 65535)
}
