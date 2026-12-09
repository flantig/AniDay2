package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

// taggedGIF encodes a 3-frame animation with loopCount, then injects a
// comment and an XMP application extension before the first frame and a
// second comment between frames.
func taggedGIF(tb testing.TB, loopCount int) ([]byte, *gif.GIF) {
	tb.Helper()
	pal := color.Palette{color.RGBA{A: 255}, color.RGBA{R: 255, A: 255}, color.RGBA{G: 255, A: 255}}
	anim := &gif.GIF{LoopCount: loopCount, Delay: []int{5, 10, 15}}
	for i := range 3 {
		frame := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
		for p := range frame.Pix {
			frame.Pix[p] = uint8((p + i) % 3)
		}
		anim.Image = append(anim.Image, frame)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		tb.Fatalf("gif.EncodeAll: %v", err)
	}

	comment := []byte{gifExtension, gifComment, 14}
	comment = append(append(comment, "SECRET-COMMENT"...), 0)
	xmp := append([]byte{gifExtension, gifAppLabel, 11}, "XMP DataXMP"...)
	xmp = append(append(append(xmp, 10), "SECRET-XMP"...), 0)

	src := buf.Bytes()
	first := bytes.IndexByte(src[13+gifColorTableSize(src[10]):], gifExtension) + 13 + gifColorTableSize(src[10])
	second := bytes.LastIndex(src, []byte{gifExtension, 0xF9})
	out := append([]byte{}, src[:first]...)
	out = append(append(out, comment...), xmp...)
	out = append(out, src[first:second]...)
	out = append(out, comment...)
	return append(out, src[second:]...), anim
}

func TestStripGIFForcesLoopAndDropsExtensions(t *testing.T) {
	for _, loop := range []int{-1, 0, 5} {
		src, want := taggedGIF(t, loop)
		out, err := StripMetadata(context.Background(), src)
		if err != nil {
			t.Fatalf("loop %d: StripMetadata: %v", loop, err)
		}

		got, err := gif.DecodeAll(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("loop %d: DecodeAll: %v", loop, err)
		}
		if got.LoopCount != 0 || len(got.Image) != 3 || bytes.Count(out, []byte("NETSCAPE2.0")) != 1 {
			t.Fatalf("loop %d: LoopCount=%d frames=%d", loop, got.LoopCount, len(got.Image))
		}
		for i := range 3 {
			if got.Delay[i] != want.Delay[i] || !bytes.Equal(got.Image[i].Pix, want.Image[i].Pix) {
				t.Fatalf("loop %d: frame %d changed", loop, i)
			}
		}
		assertNoSecrets(t, out)
		if again, err := StripMetadata(context.Background(), out); err != nil || !bytes.Equal(again, out) {
			t.Fatalf("loop %d: stripping twice changed the output (err=%v)", loop, err)
		}
	}
}

func TestStripGIFStillImage(t *testing.T) {
	var buf bytes.Buffer
	src := gradientImage(8, 8)
	if err := gif.Encode(&buf, src, nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	out, err := StripMetadata(context.Background(), buf.Bytes())
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	assertSamePixels(t, decodePixels(t, buf.Bytes()), decodePixels(t, out))
}

// gifWithFrames encodes frames 1x1 images on a width x height canvas; only
// the header values matter to the limit checks.
func gifWithFrames(tb testing.TB, width, height, frames int) []byte {
	tb.Helper()
	pal := color.Palette{color.Black, color.White}
	anim := &gif.GIF{Config: image.Config{ColorModel: pal, Width: width, Height: height}}
	for range frames {
		anim.Image = append(anim.Image, image.NewPaletted(image.Rect(0, 0, 1, 1), pal))
		anim.Delay = append(anim.Delay, 2)
	}

	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, anim); err != nil {
		tb.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestStripGIFAnimationLimits(t *testing.T) {
	cases := []struct {
		name         string
		w, h, frames int
		wantTooLarge bool
	}{
		{"side over 4096", 4097, 2, 2, true},
		{"canvas over 4 MP", 2001, 2000, 2, true},
		{"over 300 frames", 2, 2, 301, true},
		{"over 150M total pixels", 2000, 2000, 38, true},
		{"at total pixel limit", 2000, 2000, 37, false},
		{"still image ignores animation limits", 5000, 5000, 1, false},
	}
	for _, tc := range cases {
		_, err := StripMetadata(context.Background(), gifWithFrames(t, tc.w, tc.h, tc.frames))
		if got := errors.Is(err, ErrAnimationTooLarge); got != tc.wantTooLarge {
			t.Fatalf("%s: err = %v, want too large = %v", tc.name, err, tc.wantTooLarge)
		}
	}
}

// TestStripGIFKeepsICCProfile adds an ICCRGBG1 application extension next to
// the XMP one: the colour profile must survive, XMP must not, and the result
// must still decode and strip idempotently.
func TestStripGIFKeepsICCProfile(t *testing.T) {
	src, _ := taggedGIF(t, 0)
	icc := append([]byte{gifExtension, gifAppLabel, 11}, "ICCRGBG1012"...)
	icc = append(append(append(icc, 12), "FAKE-PROFILE"...), 0)
	at := bytes.Index(src, []byte("XMP DataXMP")) - 3
	src = append(append(append([]byte{}, src[:at]...), icc...), src[at:]...)

	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	if !bytes.Contains(out, icc) || bytes.Contains(out, []byte("SECRET-XMP")) {
		t.Fatalf("want ICC block kept and XMP dropped")
	}
	if _, err := gif.DecodeAll(bytes.NewReader(out)); err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	assertStripInvariants(t, out)
}
