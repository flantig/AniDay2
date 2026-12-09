package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

// riffChunkBytes builds one RIFF chunk with a pad byte after odd payloads.
func riffChunkBytes(fourCC string, payload []byte) []byte {
	return appendRIFFChunk(nil, fourCC, payload)
}

func riffFile(chunks ...[]byte) []byte {
	body := bytes.Join(chunks, nil)
	out := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body)+4))
	return append(append(out, "WEBP"...), body...)
}

// vp8xChunk builds a VP8X chunk for a 1x1 canvas with the given flags.
func vp8xChunk(flags byte) []byte {
	return riffChunkBytes("VP8X", []byte{flags, 0, 0, 0, 0, 0, 0, 0, 0, 0})
}

func TestStripWebPDropsExifAndXMP(t *testing.T) {
	vp8l := minimalLosslessWebP[12:]
	src := riffFile(
		vp8xChunk(0x20|0x10|webpFlagEXIF|webpFlagXMP),
		riffChunkBytes("ICCP", []byte("fake-icc")),
		vp8l,
		riffChunkBytes("EXIF", append([]byte("II*\x00"), "SECRET-EXIF"...)),
		riffChunkBytes("XMP ", []byte("SECRET-XMP!")),
	)

	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	if flags := out[20]; flags != 0x30 {
		t.Fatalf("VP8X flags = %#x, want 0x30", flags)
	}
	if size := binary.LittleEndian.Uint32(out[4:]); int(size) != len(out)-8 {
		t.Fatalf("RIFF size %d, want %d", size, len(out)-8)
	}
	if !bytes.Contains(out, []byte("fake-icc")) {
		t.Fatalf("ICCP chunk dropped")
	}
	assertNoSecrets(t, out)
	if src[20] != 0x3C {
		t.Fatalf("input buffer was modified")
	}

	if _, err := webp.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped WebP does not decode: %v", err)
	}
}

func TestAnimatedWebPRejected(t *testing.T) {
	inputs := map[string][]byte{
		"VP8X animation flag": riffFile(vp8xChunk(webpFlagAnimation), minimalLosslessWebP[12:]),
		"ANIM chunk":          riffFile(vp8xChunk(0), riffChunkBytes("ANIM", make([]byte, 6)), minimalLosslessWebP[12:]),
	}
	for name, src := range inputs {
		if _, err := StripMetadata(context.Background(), src); !errors.Is(err, ErrAnimatedWebP) {
			t.Fatalf("%s: StripMetadata err = %v", name, err)
		}
		if _, err := AnalyzeImage(src); !errors.Is(err, ErrAnimatedWebP) {
			t.Fatalf("%s: AnalyzeImage err = %v", name, err)
		}
	}

	if _, err := StripMetadata(context.Background(), minimalLosslessWebP); err != nil {
		t.Fatalf("still WebP rejected: %v", err)
	}
}

// webpChunkTypes lists the FourCCs of a WebP's chunks in order.
func webpChunkTypes(tb testing.TB, data []byte) []string {
	tb.Helper()
	chunks, err := webpChunks(data)
	if err != nil {
		tb.Fatalf("webpChunks: %v", err)
	}
	var types []string
	for _, c := range chunks {
		types = append(types, c.fourCC)
	}
	return types
}

func TestStripWebPKeepsMinimalOrientation(t *testing.T) {
	vp8l := minimalLosslessWebP[12:]
	exif := func(orient uint16) []byte {
		return riffChunkBytes("EXIF", append([]byte(exifHeader), exifTIFF(tagOrientation, orient)...))
	}

	src := riffFile(vp8xChunk(webpFlagEXIF|webpFlagXMP), vp8l, exif(6), riffChunkBytes("XMP ", []byte("SECRET-XMP!")))
	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	if got := strings.Join(webpChunkTypes(t, out), ","); got != "VP8X,VP8L,EXIF" {
		t.Fatalf("chunks = %s, want VP8X,VP8L,EXIF", got)
	}
	if flags := out[20]; flags != webpFlagEXIF {
		t.Fatalf("VP8X flags = %#x, want EXIF only", flags)
	}
	chunks, _ := webpChunks(out)
	if payload := chunks[2].raw[8:]; len(payload) != 26 || readOrientation(payload) != 6 {
		t.Fatalf("EXIF not minimal: %d bytes", len(payload))
	}
	assertNoSecrets(t, out)
	assertStripInvariants(t, out)
	if _, err := webp.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("stripped WebP does not decode: %v", err)
	}

	upright, err := StripMetadata(context.Background(), riffFile(vp8xChunk(webpFlagEXIF), vp8l, exif(1)))
	if err != nil || bytes.Contains(upright, []byte("EXIF")) || upright[20] != 0 {
		t.Fatalf("orientation 1 should drop EXIF and its flag (err=%v)", err)
	}

	simple, err := StripMetadata(context.Background(), riffFile(vp8l, exif(6)))
	if err != nil || bytes.Contains(simple, []byte("EXIF")) {
		t.Fatalf("simple-format WebP cannot carry EXIF (err=%v)", err)
	}
}
