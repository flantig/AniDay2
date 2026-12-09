package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// taggedPNG encodes a paletted image with a transparent entry (PLTE + tRNS)
// and injects metadata, colour and HDR colour chunks right after IHDR.
func taggedPNG(tb testing.TB, orient uint16) []byte {
	tb.Helper()
	pal := color.Palette{color.NRGBA{A: 0}, color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 128}}
	img := image.NewPaletted(image.Rect(0, 0, 6, 4), pal)
	for i := range img.Pix {
		img.Pix[i] = uint8(i % 3)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		tb.Fatalf("png.Encode: %v", err)
	}

	chunks, err := pngChunks(buf.Bytes())
	if err != nil {
		tb.Fatalf("pngChunks: %v", err)
	}
	out := append([]byte(pngSignature), chunks[0].raw...)
	out = appendPNGChunk(out, "tEXt", []byte("Comment\x00SECRET-TEXT"))
	out = appendPNGChunk(out, "eXIf", exifTIFF(tagOrientation, orient))
	out = appendPNGChunk(out, "iCCP", []byte("icc\x00\x00fake-profile"))
	out = appendPNGChunk(out, "gAMA", []byte{0, 0, 0xB1, 0x8F})
	out = appendPNGChunk(out, "cICP", []byte{9, 16, 0, 1})
	out = appendPNGChunk(out, "mDCv", make([]byte, 24))
	out = appendPNGChunk(out, "cLLi", make([]byte, 8))
	out = appendPNGChunk(out, "tIME", []byte{0x07, 0xEA, 12, 8, 1, 2, 3})
	out = appendPNGChunk(out, "pHYs", make([]byte, 9))
	out = appendPNGChunk(out, "prVt", []byte("SECRET-PRIVATE"))
	for _, c := range chunks[1:] {
		out = append(out, c.raw...)
	}
	return out
}

func pngChunkTypes(tb testing.TB, data []byte) []string {
	tb.Helper()
	chunks, err := pngChunks(data)
	if err != nil {
		tb.Fatalf("pngChunks: %v", err)
	}
	var types []string
	for _, c := range chunks {
		if want := crc32.ChecksumIEEE(c.raw[4 : len(c.raw)-4]); binary.BigEndian.Uint32(c.raw[len(c.raw)-4:]) != want {
			tb.Fatalf("bad CRC on %s", c.typ)
		}
		types = append(types, c.typ)
	}
	return types
}

func TestStripPNGKeepsColourHDRAndOrientationOnly(t *testing.T) {
	src := taggedPNG(t, 8)
	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}

	got := pngChunkTypes(t, out)
	want := []string{"IHDR", "eXIf", "iCCP", "gAMA", "cICP", "mDCv", "cLLi", "PLTE", "tRNS", "IDAT", "IEND"}
	if len(got) != len(want) {
		t.Fatalf("chunks = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("chunks = %v, want %v", got, want)
		}
	}

	chunks, _ := pngChunks(out)
	if len(chunks[1].data) != 26 || readOrientation(chunks[1].data) != 8 {
		t.Fatalf("eXIf not minimal: %d bytes", len(chunks[1].data))
	}
	assertNoSecrets(t, out)
	assertSamePixels(t, decodePixels(t, src), decodePixels(t, out))

	noOrient, err := StripMetadata(context.Background(), taggedPNG(t, 1))
	if err != nil || bytes.Contains(noOrient, []byte("eXIf")) {
		t.Fatalf("orientation 1 should drop eXIf entirely (err=%v)", err)
	}
}

func TestPNGChunkCap(t *testing.T) {
	build := func(total int) []byte {
		out := appendPNGChunk([]byte(pngSignature), "IHDR", make([]byte, 13))
		for range total - 2 {
			out = appendPNGChunk(out, "tEXt", nil)
		}
		return appendPNGChunk(out, "IEND", nil)
	}

	if chunks, err := pngChunks(build(maxPNGChunks)); err != nil || len(chunks) != maxPNGChunks {
		t.Fatalf("%d chunks: got %d, %v", maxPNGChunks, len(chunks), err)
	}
	if _, err := StripMetadata(context.Background(), build(maxPNGChunks+1)); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("%d chunks: err = %v, want ErrInvalidImage", maxPNGChunks+1, err)
	}
}
