package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

func gradientImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 128, A: 255})
		}
	}
	return img
}

func decodePixels(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		tb.Fatalf("image.Decode: %v", err)
	}
	return img
}

func assertSamePixels(tb testing.TB, a, b image.Image) {
	tb.Helper()
	if a.Bounds() != b.Bounds() {
		tb.Fatalf("bounds %v != %v", a.Bounds(), b.Bounds())
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				tb.Fatalf("pixel (%d,%d) differs: %v vs %v", x, y, a.At(x, y), b.At(x, y))
			}
		}
	}
}

func assertNoSecrets(tb testing.TB, data []byte) {
	tb.Helper()
	for _, s := range []string{"SECRET", "THUMBNAIL"} {
		if bytes.Contains(data, []byte(s)) {
			tb.Fatalf("output still contains %q", s)
		}
	}
}

func TestStripMetadataRejectsUnknownAndOversize(t *testing.T) {
	if _, err := StripMetadata(context.Background(), []byte("BM not supported")); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("unknown format err = %v", err)
	}

	// A JPEG whose COM segments pad it past 8 MiB strips back under the limit,
	// while one whose entropy data alone is over the limit stays too large.
	src := taggedJPEG(t, tagOrientation, 1)
	pad := buildJPEGSegment(jpegCOM, make([]byte, 60000))
	padded := append([]byte{}, src[:2]...)
	for range 150 {
		padded = append(padded, pad...)
	}
	padded = append(padded, src[2:]...)
	if _, err := StripMetadata(context.Background(), padded); err != nil {
		t.Fatalf("padded JPEG: %v", err)
	}

	big := append([]byte{}, src[:len(src)-2]...)
	big = append(big, make([]byte, 9<<20)...)
	big = append(big, 0xFF, jpegEOI)
	if _, err := StripMetadata(context.Background(), big); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("oversize JPEG err = %v, want ErrOutputTooLarge", err)
	}
}

func TestAnalyzeImageSideLimit(t *testing.T) {
	if _, err := AnalyzeImage(craftPNGHeader(16385, 10)); err == nil || !bytes.Contains([]byte(err.Error()), []byte("side limit")) {
		t.Fatalf("expected side limit error, got %v", err)
	}
}
