package media

import (
	"bytes"
	"context"
	"testing"

	"github.com/flantig/AniDay2/submitapi"
)

// assertStripInvariants checks what every successful strip must satisfy: the
// size cap holds, and stripping the output again is a no-op (except for APNG,
// whose first pass converts to GIF and is checked on the GIF instead).
func assertStripInvariants(t *testing.T, out []byte) {
	t.Helper()
	if len(out) > submitapi.MaxImageBytes {
		t.Fatalf("output %d bytes over the limit", len(out))
	}

	again, err := StripMetadata(context.Background(), out)
	if err != nil {
		t.Fatalf("re-strip failed: %v", err)
	}
	if !bytes.Equal(again, out) {
		t.Fatalf("stripping is not idempotent")
	}
}

func FuzzStripJPEG(f *testing.F) {
	f.Add(taggedJPEG(f, tagOrientation, 6))
	f.Add(taggedJPEG(f, tagOrientation, 1))
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xD9})

	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := stripJPEG(data)
		if err != nil {
			return
		}
		if !bytes.HasPrefix(out, []byte{0xFF, jpegSOI}) || !bytes.HasSuffix(out, []byte{0xFF, jpegEOI}) {
			t.Fatalf("output lacks SOI or EOI")
		}
		if again, err := stripJPEG(out); err != nil || !bytes.Equal(again, out) {
			t.Fatalf("stripping is not idempotent (err=%v)", err)
		}
	})
}

func FuzzStripPNG(f *testing.F) {
	f.Add(taggedPNG(f, 6))
	f.Add(buildAPNG(f, 4, 3, []testFrame{
		{img: solid(4, 3, testRed), delayNum: 1},
		{img: solid(2, 2, testBlue), x: 1, y: 1, dispose: apngDisposePrevious, blend: 1},
	}))

	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := StripMetadata(context.Background(), append([]byte(pngSignature), data[min(len(data), len(pngSignature)):]...))
		if err == nil {
			assertStripInvariants(t, out)
		}
	})
}

// FuzzAPNGReader drives the APNG chunk reader and, for small canvases, the
// full decode, composite and GIF encode path.
func FuzzAPNGReader(f *testing.F) {
	f.Add(buildAPNG(f, 6, 4, []testFrame{
		{img: solid(6, 4, testRed), delayNum: 1},
		{img: solid(3, 2, testClear), x: 1, y: 1, dispose: apngDisposeBackground, blend: 1},
		{img: solid(2, 2, testGreen), x: 4, y: 2, dispose: apngDisposePrevious},
	}))
	f.Add(apngHeadersOnly(4, 4, 3))

	f.Fuzz(func(t *testing.T, data []byte) {
		chunks, err := pngChunks(data)
		if err != nil || len(chunks) == 0 {
			return
		}
		anim, err := parseAPNG(chunks)
		if err != nil || anim == nil || anim.width*anim.height > 64*64 {
			return
		}
		if out, err := convertAPNG(context.Background(), anim); err == nil {
			assertStripInvariants(t, out)
		}
	})
}

func FuzzStripGIF(f *testing.F) {
	src, _ := taggedGIF(f, 5)
	f.Add(src)
	f.Add(gifWithFrames(f, 3, 3, 4))

	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := stripGIF(data)
		if err == nil {
			assertStripInvariants(t, out)
		}
	})
}

func FuzzStripWebP(f *testing.F) {
	f.Add(riffFile(vp8xChunk(0x3C), riffChunkBytes("EXIF", []byte("x")), minimalLosslessWebP[12:]))
	f.Add(minimalLosslessWebP)

	f.Fuzz(func(t *testing.T, data []byte) {
		if !isWebP(data) {
			return
		}
		if out, err := stripWebP(data); err == nil {
			assertStripInvariants(t, out)
		}
	})
}

func FuzzReadOrientation(f *testing.F) {
	f.Add(exifTIFF(tagOrientation, 6))
	f.Add(writeMinimalTIFF(3))
	f.Add([]byte("MM\x00*\xff\xff\xff\xff"))

	f.Fuzz(func(t *testing.T, data []byte) {
		if v := readOrientation(data); v > 8 {
			t.Fatalf("orientation %d out of range", v)
		}
	})
}
