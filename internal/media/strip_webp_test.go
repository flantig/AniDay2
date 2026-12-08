package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"golang.org/x/image/webp"
)

// riffChunkBytes builds one RIFF chunk with a pad byte after odd payloads.
func riffChunkBytes(fourCC string, payload []byte) []byte {
	b := binary.LittleEndian.AppendUint32([]byte(fourCC), uint32(len(payload)))
	b = append(b, payload...)
	if len(payload)%2 == 1 {
		b = append(b, 0)
	}
	return b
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

	out, err := StripMetadata(src)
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
		if _, err := StripMetadata(src); !errors.Is(err, ErrAnimatedWebP) {
			t.Fatalf("%s: StripMetadata err = %v", name, err)
		}
		if _, err := AnalyzeImage(src); !errors.Is(err, ErrAnimatedWebP) {
			t.Fatalf("%s: AnalyzeImage err = %v", name, err)
		}
	}

	if _, err := StripMetadata(minimalLosslessWebP); err != nil {
		t.Fatalf("still WebP rejected: %v", err)
	}
}
