package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

type testFrame struct {
	img                *image.NRGBA // frame pixels; bounds give the frame size
	x, y               int
	delayNum, delayDen uint16
	dispose, blend     byte
}

// rgbaIDAT zlib-compresses img as 8-bit RGBA scanlines with filter 0, so
// every frame shares colour type 6 regardless of its opacity.
func rgbaIDAT(tb testing.TB, img *image.NRGBA) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	for y := range img.Rect.Dy() {
		row := img.Pix[y*img.Stride : y*img.Stride+img.Rect.Dx()*4]
		if _, err := zw.Write(append([]byte{0}, row...)); err != nil {
			tb.Fatalf("zlib write: %v", err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

// buildAPNG writes an RGBA APNG with acTL num_plays 3 (so the forced loop is
// visible), frame 0 in IDAT and later frames in fdAT, numbering fcTL and
// fdAT chunks with one shared sequence counter as the spec requires.
func buildAPNG(tb testing.TB, w, h int, frames []testFrame) []byte {
	tb.Helper()
	be := binary.BigEndian
	ihdr := be.AppendUint32(be.AppendUint32(nil, uint32(w)), uint32(h))
	out := appendPNGChunk([]byte(pngSignature), "IHDR", append(ihdr, 8, 6, 0, 0, 0))
	out = appendPNGChunk(out, "acTL", be.AppendUint32(be.AppendUint32(nil, uint32(len(frames))), 3))

	seq := uint32(0)
	for i, f := range frames {
		fc := be.AppendUint32(nil, seq)
		for _, v := range []int{f.img.Rect.Dx(), f.img.Rect.Dy(), f.x, f.y} {
			fc = be.AppendUint32(fc, uint32(v))
		}
		fc = be.AppendUint16(be.AppendUint16(fc, f.delayNum), f.delayDen)
		out = appendPNGChunk(out, "fcTL", append(fc, f.dispose, f.blend))
		seq++

		data := rgbaIDAT(tb, f.img)
		if i == 0 {
			out = appendPNGChunk(out, "IDAT", data)
			continue
		}
		out = appendPNGChunk(out, "fdAT", append(be.AppendUint32(nil, seq), data...))
		seq++
	}

	return appendPNGChunk(out, "IEND", nil)
}

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

var (
	testRed   = color.NRGBA{R: 255, A: 255}
	testGreen = color.NRGBA{G: 255, A: 255}
	testBlue  = color.NRGBA{B: 255, A: 255}
	testClear = color.NRGBA{}
)

func convertToGIF(tb testing.TB, src []byte) *gif.GIF {
	tb.Helper()
	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		tb.Fatalf("StripMetadata: %v", err)
	}
	if !bytes.HasPrefix(out, gif89Magic) {
		tb.Fatalf("APNG was not converted to GIF")
	}
	g, err := gif.DecodeAll(bytes.NewReader(out))
	if err != nil {
		tb.Fatalf("gif.DecodeAll: %v", err)
	}
	return g
}

func TestConvertAPNGThreeFrames(t *testing.T) {
	src := buildAPNG(t, 8, 6, []testFrame{
		{img: solid(8, 6, testRed), delayNum: 10, delayDen: 100},
		{img: solid(8, 6, testGreen), delayNum: 1, delayDen: 100},
		{img: solid(8, 6, testBlue), delayNum: 3, delayDen: 10},
	})

	g := convertToGIF(t, src)
	if g.LoopCount != 0 || len(g.Image) != 3 || g.Config.Width != 8 || g.Config.Height != 6 {
		t.Fatalf("LoopCount=%d frames=%d canvas=%dx%d", g.LoopCount, len(g.Image), g.Config.Width, g.Config.Height)
	}
	if want := []int{10, 2, 30}; g.Delay[0] != want[0] || g.Delay[1] != want[1] || g.Delay[2] != want[2] {
		t.Fatalf("delays = %v, want %v", g.Delay, want)
	}
	for i, want := range []color.NRGBA{testRed, testGreen, testBlue} {
		assertGIFPixel(t, g, i, 3, 3, want)
	}

	out, _ := StripMetadata(context.Background(), src)
	info, err := AnalyzeImage(out)
	if err != nil || info.Ext != ".gif" || info.Width != 8 || info.Height != 6 {
		t.Fatalf("AnalyzeImage on converted GIF: info=%+v err=%v", info, err)
	}
}

// TestConvertAPNGDisposeAndBlend checks each dispose_op and blend_op on an
// 8x6 canvas: frame 1 blends OVER with a transparent left half and disposes
// to BACKGROUND; frame 2 writes SOURCE and disposes to PREVIOUS, so frame 3
// must show frame 2's area restored to red.
func TestConvertAPNGDisposeAndBlend(t *testing.T) {
	half := solid(4, 3, testClear)
	draw.Draw(half, image.Rect(2, 0, 4, 3), image.NewUniform(testBlue), image.Point{}, draw.Src)

	g := convertToGIF(t, buildAPNG(t, 8, 6, []testFrame{
		{img: solid(8, 6, testRed), delayNum: 1, dispose: apngDisposeNone, blend: apngBlendSource},
		{img: half, x: 2, y: 2, delayNum: 1, dispose: apngDisposeBackground, blend: 1},
		{img: solid(2, 2, testGreen), delayNum: 1, dispose: apngDisposePrevious, blend: apngBlendSource},
		{img: solid(2, 2, testBlue), x: 6, delayNum: 1, dispose: apngDisposeNone, blend: 1},
	}))

	checks := []struct {
		frame, x, y int
		want        color.NRGBA
	}{
		{0, 0, 0, testRed},
		{1, 2, 3, testRed}, {1, 4, 3, testBlue}, {1, 0, 0, testRed},
		{2, 0, 0, testGreen}, {2, 3, 3, testClear}, {2, 5, 4, testClear}, {2, 7, 5, testRed},
		{3, 0, 0, testRed}, {3, 1, 1, testRed}, {3, 3, 3, testClear}, {3, 6, 0, testBlue}, {3, 7, 5, testRed},
	}
	for _, c := range checks {
		assertGIFPixel(t, g, c.frame, c.x, c.y, c.want)
	}
	for i, d := range g.Disposal {
		if d != gif.DisposalBackground {
			t.Fatalf("frame %d disposal %d, want DisposalBackground", i, d)
		}
	}
}

func assertGIFPixel(tb testing.TB, g *gif.GIF, frame, x, y int, want color.NRGBA) {
	tb.Helper()
	got := color.NRGBAModel.Convert(g.Image[frame].At(x, y)).(color.NRGBA)
	if want.A == 0 {
		if got.A != 0 {
			tb.Fatalf("frame %d (%d,%d) = %v, want transparent", frame, x, y, got)
		}
		return
	}
	if got != want {
		tb.Fatalf("frame %d (%d,%d) = %v, want %v", frame, x, y, got, want)
	}
}

func TestStillAPNGStaysPNG(t *testing.T) {
	src := buildAPNG(t, 4, 4, []testFrame{{img: solid(4, 4, testRed), delayNum: 1}})
	out, err := StripMetadata(context.Background(), src)
	if err != nil {
		t.Fatalf("StripMetadata: %v", err)
	}
	if !bytes.HasPrefix(out, []byte(pngSignature)) || bytes.Contains(out, []byte("acTL")) || bytes.Contains(out, []byte("fcTL")) {
		t.Fatalf("single-frame APNG should become a plain still PNG")
	}
	assertSamePixels(t, decodePixels(t, src), decodePixels(t, out))
}

// apngHeadersOnly declares a w x h canvas with n 1x1 frames whose data is
// garbage. Limits must trip before any decode, which would otherwise fail
// with ErrInvalidImage.
func apngHeadersOnly(w, h, n int) []byte {
	be := binary.BigEndian
	ihdr := be.AppendUint32(be.AppendUint32(nil, uint32(w)), uint32(h))
	out := appendPNGChunk([]byte(pngSignature), "IHDR", append(ihdr, 8, 6, 0, 0, 0))
	out = appendPNGChunk(out, "acTL", be.AppendUint32(be.AppendUint32(nil, uint32(n)), 0))
	for i := range n {
		fc := be.AppendUint32(nil, uint32(2*i))
		fc = be.AppendUint32(be.AppendUint32(fc, 1), 1)
		fc = append(fc, make([]byte, 8+4)...)
		out = appendPNGChunk(out, "fcTL", append(fc, 0, 0))
		out = appendPNGChunk(out, "fdAT", be.AppendUint32([]byte{}, uint32(2*i+1)))
	}
	return appendPNGChunk(out, "IEND", nil)
}

// TestConvertAPNGLimitsBeforeDecode uses 1x1 frames throughout: every frame
// is quantized and encoded at full canvas size, so the total-pixel cap must
// count frames x canvas pixels, never the frame rectangles.
func TestConvertAPNGLimitsBeforeDecode(t *testing.T) {
	cases := []struct {
		name    string
		w, h, n int
		want    error
	}{
		{"side over 4096", 4097, 1, 2, ErrAnimationTooLarge},
		{"canvas over 4 MP", 2001, 2000, 2, ErrAnimationTooLarge},
		{"over 300 frames", 2, 2, 301, ErrAnimationTooLarge},
		{"over 150M total pixels", 2000, 2000, 38, ErrAnimationTooLarge},
		{"within limits reaches the decoder", 2000, 2000, 37, ErrInvalidImage},
		{"300 1x1 frames cost the full 708x708 canvas", 708, 708, 300, ErrAnimationTooLarge},
		{"300 1x1 frames on 707x707 reach the decoder", 707, 707, 300, ErrInvalidImage},
	}
	for _, tc := range cases {
		_, err := StripMetadata(context.Background(), apngHeadersOnly(tc.w, tc.h, tc.n))
		if !errors.Is(err, tc.want) || (tc.want == ErrInvalidImage && errors.Is(err, ErrAnimationTooLarge)) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestConvertAPNGRejectsBadFrames(t *testing.T) {
	src := buildAPNG(t, 4, 4, []testFrame{
		{img: solid(4, 4, testRed)},
		{img: solid(3, 3, testBlue), x: 2, y: 2},
	})
	if _, err := StripMetadata(context.Background(), src); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("frame outside canvas: err = %v", err)
	}
}

// noisyFrames builds n identical frames whose rows all repeat one row of
// hashed colour noise. Deflate shrinks the repeated rows to almost nothing,
// while the dithered GIF frames stay near 1 byte per pixel, so a small input
// converts to an output over MaxImageBytes.
func noisyFrames(w, h, n int) []testFrame {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for p := 0; p < len(img.Pix); p += 4 {
		v := uint32(p%img.Stride/4) * 2654435761
		img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = byte(v>>24), byte(v>>16), byte(v>>8), 255
	}

	frames := make([]testFrame, n)
	for i := range frames {
		frames[i] = testFrame{img: img, delayNum: 1}
	}
	return frames
}

func TestConvertAPNGOutputTooLarge(t *testing.T) {
	src := buildAPNG(t, 1000, 1000, noisyFrames(1000, 1000, 12))
	if _, err := StripMetadata(context.Background(), src); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("err = %v, want ErrOutputTooLarge", err)
	}
}

func TestGIFDelay(t *testing.T) {
	cases := []struct {
		num, den uint16
		want     int
	}{
		{10, 100, 10}, {1, 100, 2}, {0, 0, 2}, {0, 100, 2}, {3, 10, 30},
		{1, 3, 33}, {2, 3, 67}, {65535, 1, 65535}, {7, 0, 7},
	}
	for _, c := range cases {
		if got := gifDelay(c.num, c.den); got != c.want {
			t.Fatalf("gifDelay(%d, %d) = %d, want %d", c.num, c.den, got, c.want)
		}
	}
}

// BenchmarkConvertAPNGMaxAnimation converts the largest animation the limits
// allow (2000x2000 canvas, 37 full-canvas frames, 148M pixels) and reports
// the peak live heap sampled every millisecond alongside B/op. Solid palette
// colours keep the GIF under MaxImageBytes so every frame is processed.
// Run with: go test -run x -bench ConvertAPNGMaxAnimation -benchtime 1x ./internal/media
func BenchmarkConvertAPNGMaxAnimation(b *testing.B) {
	imgs := []*image.NRGBA{solid(2000, 2000, testRed), solid(2000, 2000, testGreen), solid(2000, 2000, testBlue)}
	frames := make([]testFrame, 37)
	for i := range frames {
		frames[i] = testFrame{img: imgs[i%3], delayNum: 1}
	}
	src := buildAPNG(b, 2000, 2000, frames)
	frames, imgs = nil, nil
	runtime.GC()

	var peak atomic.Uint64
	done := make(chan struct{})
	go sampleHeapPeak(&peak, done)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := StripMetadata(context.Background(), src); err != nil {
			b.Fatalf("StripMetadata: %v", err)
		}
	}
	b.StopTimer()
	close(done)
	b.ReportMetric(float64(peak.Load())/(1<<20), "peak-heap-MiB")
}

func sampleHeapPeak(peak *atomic.Uint64, done <-chan struct{}) {
	var m runtime.MemStats
	for {
		select {
		case <-done:
			return
		default:
		}
		runtime.ReadMemStats(&m)
		if m.HeapAlloc > peak.Load() {
			peak.Store(m.HeapAlloc)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestConvertAPNGStopsWhenContextEnds(t *testing.T) {
	src := buildAPNG(t, 8, 6, []testFrame{{img: solid(8, 6, testRed)}, {img: solid(8, 6, testBlue)}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := StripMetadata(ctx, src); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
