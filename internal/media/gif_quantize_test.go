package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"testing"
)

// gradient fills a w x h canvas with a smooth 2D ramp (red along x, blue
// down y, green between), the kind of content a fixed colour cube bands.
func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			r, b := x*255/(w-1), 255-y*255/(h-1)
			img.SetRGBA(x, y, color.RGBA{R: uint8(r), G: uint8((r + 255 - b) / 2), B: uint8(b), A: 255})
		}
	}
	return img
}

// meanDitherError dithers src with q and returns the mean absolute
// per-channel difference between each source pixel and its palette colour.
func meanDitherError(q *gifQuantizer, src *image.RGBA) float64 {
	dst := image.NewPaletted(src.Rect, q.palette)
	q.dither(dst, src)

	var sum int
	for i, idx := range dst.Pix {
		for k, v := range q.rgb[idx] {
			sum += max(int(src.Pix[i*4+k])-int(v), int(v)-int(src.Pix[i*4+k]))
		}
	}
	return float64(sum) / float64(len(dst.Pix)*3)
}

// TestAdaptivePaletteBeatsFixedCube compares the median-cut palette with the
// 6x7x6 cube the converter used before, both dithered the same way.
func TestAdaptivePaletteBeatsFixedCube(t *testing.T) {
	src := gradient(256, 256)
	hist := newColorHistogram(256*256, 256)
	hist.add(src)
	adaptive := hist.quantizer()

	var cube []color.RGBA
	for r := range 6 {
		for g := range 7 {
			for b := range 6 {
				cube = append(cube, color.RGBA{R: uint8(r * 51), G: uint8(g * 255 / 6), B: uint8(b * 51), A: 255})
			}
		}
	}

	got, old := meanDitherError(adaptive, src), meanDitherError(newGIFQuantizer(cube, false), src)
	t.Logf("mean abs channel error: adaptive %.2f (%d colours), cube %.2f (%d colours)", got, len(adaptive.palette), old, len(cube))
	if len(adaptive.palette) != 256 || adaptive.transparent != -1 {
		t.Fatalf("opaque gradient palette: %d entries, transparent %d", len(adaptive.palette), adaptive.transparent)
	}
	if got*2 > old {
		t.Fatalf("adaptive error %.2f is not clearly below cube error %.2f", got, old)
	}
}

// TestConvertAPNGGlobalPalette checks a two-frame gradient animation with a
// transparent stripe: one global table of 256 entries including exactly one
// transparent slot, no local tables, the stripe kept transparent, and
// byte-identical output across runs.
func TestConvertAPNGGlobalPalette(t *testing.T) {
	frames := make([]testFrame, 2)
	for i := range frames {
		img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
		for p := 0; p < len(img.Pix); p += 4 {
			x, y := p/4%64, p/4/64
			img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = byte(x*4+i), byte(y*2), byte(255-y*4), 255
			if x < 4 {
				img.Pix[p+3] = 0
			}
		}
		frames[i] = testFrame{img: img, delayNum: 1}
	}
	src := buildAPNG(t, 64, 64, frames)

	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	if again, _ := StripMetadata(context.Background(), src); !bytes.Equal(again, out) {
		t.Fatalf("conversion is not deterministic")
	}

	g := convertToGIF(t, src)
	palette := g.Image[1].Palette
	seeThrough := 0
	for _, c := range palette {
		if _, _, _, a := c.RGBA(); a == 0 {
			seeThrough++
		}
	}
	if len(palette) != 256 || seeThrough != 1 {
		t.Fatalf("global palette has %d entries, %d transparent; want 256 and 1", len(palette), seeThrough)
	}
	assertGIFPixel(t, g, 1, 2, 30, testClear)

	for pos := 13 + gifColorTableSize(out[10]); out[pos] != gifTrailer; {
		end, _, isFrame, err := gifBlockEnd(out, pos)
		if err != nil {
			t.Fatalf("gifBlockEnd: %v", err)
		}
		if isFrame && out[pos+9]&0x80 != 0 {
			t.Fatalf("frame at %d carries a local colour table", pos)
		}
		pos = end
	}
}
