package media

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/gif"

	"github.com/flantig/AniDay2/submitapi"
)

// convertAPNG makes two passes over the animation. The first samples every
// composited frame into a colour histogram and builds one global palette by
// median cut; the second dithers each frame onto that palette and streams it
// into a looping GIF. Conversion aborts with ErrOutputTooLarge once the GIF
// passes MaxImageBytes, which only the second pass can notice.
func convertAPNG(ctx context.Context, a *apngImage) ([]byte, error) {
	hist := newColorHistogram(a.width*a.height*len(a.frames), a.width)
	err := a.composite(ctx, func(canvas *image.RGBA, _ *apngFrame) error {
		hist.add(canvas)
		return nil
	})
	if err != nil {
		return nil, err
	}

	q := hist.quantizer()
	paletted := image.NewPaletted(image.Rect(0, 0, a.width, a.height), q.palette)
	var out []byte
	var scratch bytes.Buffer

	err = a.composite(ctx, func(canvas *image.RGBA, f *apngFrame) error {
		q.dither(paletted, canvas)

		var err error
		if out, err = appendGIFFrame(out, &scratch, paletted, f.delay); err != nil {
			return err
		}
		if len(out)+1 > submitapi.MaxImageBytes {
			return ErrOutputTooLarge
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return append(out, gifTrailer), nil
}

// composite replays the animation on one RGBA canvas (blend_op SOURCE or
// OVER, then dispose_op NONE, BACKGROUND or PREVIOUS) and hands fn the full
// canvas after each frame is drawn, before it is disposed. Frames are decoded
// afresh on every call, so memory stays near one canvas and one decoded frame,
// never all frames. ctx is checked before every frame, and its error or an
// error from fn stops the replay and is returned unwrapped.
func (a *apngImage) composite(ctx context.Context, fn func(canvas *image.RGBA, f *apngFrame) error) error {
	canvas := image.NewRGBA(image.Rect(0, 0, a.width, a.height))

	for i := range a.frames {
		if err := ctx.Err(); err != nil {
			return err
		}

		f := &a.frames[i]
		img, err := a.decodeFrame(f)
		if err != nil {
			return err
		}

		saved := snapshotForDispose(canvas, f, i == 0)
		op := draw.Over
		if f.blend == apngBlendSource {
			op = draw.Src
		}
		draw.Draw(canvas, f.rect, img, img.Bounds().Min, op)

		if err := fn(canvas, f); err != nil {
			return err
		}
		disposeFrame(canvas, f, saved, i == 0)
	}

	return nil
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

// appendGIFFrame encodes one full-canvas frame with gif.EncodeAll, passing
// the frame's palette as the global colour table so no frame repeats it in a
// local table. The first call keeps EncodeAll's header and global table and
// adds the loop-forever block after them; every call then splices the
// frame's graphic control extension, descriptor and LZW data, cutting the
// header and the 1-byte trailer. Every frame uses DisposalBackground so
// transparent pixels never show the previous frame.
func appendGIFFrame(out []byte, scratch *bytes.Buffer, frame *image.Paletted, delay int) ([]byte, error) {
	scratch.Reset()
	err := gif.EncodeAll(scratch, &gif.GIF{
		Image:    []*image.Paletted{frame},
		Delay:    []int{delay},
		Disposal: []byte{gif.DisposalBackground},
		Config: image.Config{
			ColorModel: frame.Palette,
			Width:      frame.Rect.Dx(),
			Height:     frame.Rect.Dy(),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("media: encode GIF frame: %w", err)
	}

	encoded := scratch.Bytes()
	if len(encoded) < 13 {
		return nil, fmt.Errorf("media: unexpected GIF frame layout")
	}
	header := 13 + gifColorTableSize(encoded[10])
	if len(encoded) <= header || encoded[len(encoded)-1] != gifTrailer {
		return nil, fmt.Errorf("media: unexpected GIF frame layout")
	}

	if len(out) == 0 {
		out = append(append(out, encoded[:header]...), gifLoopForever...)
	}

	return append(out, encoded[header:len(encoded)-1]...), nil
}
