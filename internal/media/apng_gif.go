package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/draw"
	"image/gif"

	"github.com/flantig/AniDay2/submitapi"
)

// convertAPNG composites each frame onto an RGBA canvas (blend_op SOURCE or
// OVER, then dispose_op NONE, BACKGROUND or PREVIOUS) and streams every
// full-canvas frame into a looping GIF as soon as it is quantized, so memory
// stays near one canvas, one decoded frame and the output, never all frames.
// Conversion aborts with ErrOutputTooLarge once the GIF passes MaxImageBytes.
func convertAPNG(a *apngImage) ([]byte, error) {
	bounds := image.Rect(0, 0, a.width, a.height)
	canvas := image.NewRGBA(bounds)
	paletted := image.NewPaletted(bounds, gifPalette)
	out := gifStreamHeader(a.width, a.height)
	var scratch bytes.Buffer

	for i := range a.frames {
		f := &a.frames[i]
		img, err := a.decodeFrame(f)
		if err != nil {
			return nil, err
		}

		saved := snapshotForDispose(canvas, f, i == 0)
		op := draw.Over
		if f.blend == apngBlendSource {
			op = draw.Src
		}
		draw.Draw(canvas, f.rect, img, img.Bounds().Min, op)

		quantizeFloydSteinberg(paletted, canvas)
		if out, err = appendGIFFrame(out, &scratch, paletted, f.delay); err != nil {
			return nil, err
		}
		if len(out)+1 > submitapi.MaxImageBytes {
			return nil, ErrOutputTooLarge
		}

		disposeFrame(canvas, f, saved, i == 0)
	}

	return append(out, gifTrailer), nil
}

// snapshotForDispose copies the frame's region before drawing when its
// dispose_op is PREVIOUS (treated as BACKGROUND on the first frame, per the
// APNG spec, so no copy is needed there). Returns nil otherwise.
func snapshotForDispose(canvas *image.RGBA, f *apngFrame, first bool) *image.RGBA {
	if f.dispose != apngDisposePrevious || first {
		return nil
	}

	saved := image.NewRGBA(f.rect)
	draw.Draw(saved, f.rect, canvas, f.rect.Min, draw.Src)

	return saved
}

// disposeFrame applies dispose_op to the frame's region after it was emitted:
// BACKGROUND clears it to transparent, PREVIOUS restores the snapshot.
func disposeFrame(canvas *image.RGBA, f *apngFrame, saved *image.RGBA, first bool) {
	switch {
	case f.dispose == apngDisposeBackground, f.dispose == apngDisposePrevious && first:
		draw.Draw(canvas, f.rect, image.Transparent, image.Point{}, draw.Src)
	case f.dispose == apngDisposePrevious:
		draw.Draw(canvas, f.rect, saved, f.rect.Min, draw.Src)
	}
}

// gifStreamHeader writes "GIF89a", a screen descriptor with no global colour
// table (every frame carries its own) and the loop-forever extension.
func gifStreamHeader(width, height int) []byte {
	out := append([]byte(nil), gif89Magic...)
	out = binary.LittleEndian.AppendUint16(out, uint16(width))
	out = binary.LittleEndian.AppendUint16(out, uint16(height))
	out = append(out, 0, 0, 0)

	return append(out, gifLoopForever...)
}

// appendGIFFrame encodes one full-canvas frame with gif.EncodeAll and splices
// its graphic control extension, descriptor, local colour table and LZW data
// onto out. With a set Config and no global palette, EncodeAll always writes a
// 13-byte header first and a 1-byte trailer last, which are cut. Every frame
// uses DisposalBackground so transparent pixels never show the previous frame.
func appendGIFFrame(out []byte, scratch *bytes.Buffer, frame *image.Paletted, delay int) ([]byte, error) {
	scratch.Reset()
	err := gif.EncodeAll(scratch, &gif.GIF{
		Image:    []*image.Paletted{frame},
		Delay:    []int{delay},
		Disposal: []byte{gif.DisposalBackground},
		Config:   image.Config{Width: frame.Rect.Dx(), Height: frame.Rect.Dy()},
	})
	if err != nil {
		return nil, fmt.Errorf("media: encode GIF frame: %w", err)
	}

	encoded := scratch.Bytes()
	if len(encoded) < 14 || encoded[len(encoded)-1] != gifTrailer {
		return nil, fmt.Errorf("media: unexpected GIF frame layout")
	}

	return append(out, encoded[13:len(encoded)-1]...), nil
}
