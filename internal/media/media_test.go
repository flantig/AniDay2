package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

// minimalLosslessWebP is a valid 1x1 transparent lossless WebP (VP8L) image.
var minimalLosslessWebP = []byte{
	0x52, 0x49, 0x46, 0x46, 0x1e, 0x00, 0x00, 0x00,
	0x57, 0x45, 0x42, 0x50, 0x56, 0x50, 0x38, 0x4c,
	0x11, 0x00, 0x00, 0x00, 0x2f, 0x00, 0x00, 0x00,
	0x00, 0x07, 0xd0, 0xff, 0xfe, 0xf7, 0xbf, 0xff,
	0x81, 0x88, 0xe8, 0x7f, 0x00, 0x00,
}

func TestAnalyzeImageFormatsAndDHashSimilarity(t *testing.T) {
	gradA := makeGradientImage(64, 48, false)
	gradALarger := makeGradientImage(128, 96, false)
	gradInverted := makeGradientImage(64, 48, true)

	pngBytes := encodePNG(t, gradA)
	jpgBytes := encodeJPEG(t, gradALarger)
	gifBytes := encodeGIF(t, gradA)
	invBytes := encodePNG(t, gradInverted)

	infoPNG, err := AnalyzeImage(pngBytes)
	if err != nil {
		t.Fatalf("AnalyzeImage PNG: %v", err)
	}
	if infoPNG.Width != 64 || infoPNG.Height != 48 || infoPNG.Ext != ".png" || infoPNG.ContentType != "image/png" {
		t.Fatalf("unexpected PNG info: %+v", infoPNG)
	}
	if len(infoPNG.SHA256) != 64 || len(infoPNG.PHashHex) != 16 {
		t.Fatalf("unexpected hash lengths: sha=%d phash=%d", len(infoPNG.SHA256), len(infoPNG.PHashHex))
	}

	infoJPG, err := AnalyzeImage(jpgBytes)
	if err != nil || infoJPG.Ext != ".jpg" || infoJPG.ContentType != "image/jpeg" {
		t.Fatalf("AnalyzeImage JPEG: info=%+v err=%v", infoJPG, err)
	}

	infoGIF, err := AnalyzeImage(gifBytes)
	if err != nil || infoGIF.Ext != ".gif" || infoGIF.ContentType != "image/gif" {
		t.Fatalf("AnalyzeImage GIF: info=%+v err=%v", infoGIF, err)
	}

	infoWebP, err := AnalyzeImage(minimalLosslessWebP)
	if err != nil || infoWebP.Ext != ".webp" || infoWebP.ContentType != "image/webp" || infoWebP.Width != 1 || infoWebP.Height != 1 {
		t.Fatalf("AnalyzeImage WebP: info=%+v err=%v", infoWebP, err)
	}

	// Resized JPEG re-encode of the same gradient should have very small Hamming distance.
	distSame, err := HammingHex(infoPNG.PHashHex, infoJPG.PHashHex)
	if err != nil || distSame > 2 {
		t.Fatalf("expected similar dHash distance <= 2, got %d err=%v", distSame, err)
	}

	// Horizontally inverted gradient should have very large Hamming distance.
	infoInv, err := AnalyzeImage(invBytes)
	if err != nil {
		t.Fatalf("AnalyzeImage inverted: %v", err)
	}
	distInv, err := HammingHex(infoPNG.PHashHex, infoInv.PHashHex)
	if err != nil || distInv < 32 {
		t.Fatalf("expected inverted dHash distance >= 32, got %d err=%v", distInv, err)
	}
}

func TestAnalyzeImagePixelBombGuard(t *testing.T) {
	// Craft a minimal PNG header declaring 10000x5000 (50M > 40M limit) without allocating image data.
	bomb := craftPNGHeader(10000, 5000)
	if _, err := AnalyzeImage(bomb); err == nil || !strings.Contains(err.Error(), "exceeds pixel limit") {
		t.Fatalf("expected pixel limit error, got %v", err)
	}
}

func TestValidateAndDownloadDiscordAttachment(t *testing.T) {
	validURLs := []string{
		"https://cdn.discordapp.com/attachments/1/2/sample.png",
		"https://media.discordapp.net/attachments/1/2/sample.webp?width=500",
	}
	for _, u := range validURLs {
		if err := ValidateDiscordAttachmentURL(u); err != nil {
			t.Errorf("ValidateDiscordAttachmentURL(%q) unexpected error: %v", u, err)
		}
	}

	badURLs := []string{
		"http://cdn.discordapp.com/attachments/1/2/sample.png",
		"https://evil.example.com/attachments/1/2/sample.png",
		"https://cdn.discordapp.com.evil.com/pic.png",
		"https://user:pass@cdn.discordapp.com/pic.png",
		"https://cdn.discordapp.com:8443/pic.png",
	}
	for _, u := range badURLs {
		if err := ValidateDiscordAttachmentURL(u); !errors.Is(err, ErrDisallowedAttachmentURL) {
			t.Errorf("ValidateDiscordAttachmentURL(%q) = %v, want ErrDisallowedAttachmentURL", u, err)
		}
	}

	pngPayload := encodePNG(t, makeGradientImage(16, 16, false))
	ctx := context.Background()

	// Allowed redirect from cdn.discordapp.com -> media.discordapp.net succeeds.
	okTransport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "cdn.discordapp.com" {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://media.discordapp.net/attachments/1/2/ok.png"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    r,
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(pngPayload)),
			Request:    r,
		}, nil
	})
	got, err := downloadDiscordAttachment(ctx, okTransport, "https://cdn.discordapp.com/attachments/1/2/ok.png", 1024*1024)
	if err != nil || !bytes.Equal(got, pngPayload) {
		t.Fatalf("allowed redirect download failed: len=%d err=%v", len(got), err)
	}

	// Redirect to disallowed host must be blocked by CheckRedirect.
	evilRedirect := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://evil.example.com/steal.png"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    r,
		}, nil
	})
	if _, err := downloadDiscordAttachment(ctx, evilRedirect, "https://cdn.discordapp.com/attachments/1/2/x.png", 1024*1024); !errors.Is(err, ErrDisallowedAttachmentURL) {
		t.Fatalf("expected ErrDisallowedAttachmentURL on evil redirect, got %v", err)
	}

	// Oversized response rejected by LimitReader.
	if _, err := downloadDiscordAttachment(ctx, okTransport, "https://media.discordapp.net/attachments/1/2/ok.png", 10); !errors.Is(err, ErrAttachmentTooLarge) {
		t.Fatalf("expected ErrAttachmentTooLarge, got %v", err)
	}

	// Non-image HTML response rejected.
	htmlTransport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       io.NopCloser(strings.NewReader("<html>not an image</html>")),
			Request:    r,
		}, nil
	})
	if _, err := downloadDiscordAttachment(ctx, htmlTransport, "https://cdn.discordapp.com/attachments/1/2/page.html", 1024); !errors.Is(err, ErrNonImageAttachment) {
		t.Fatalf("expected ErrNonImageAttachment, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func makeGradientImage(w, h int, inverted bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8((x * 255) / max(1, w-1))
			if inverted {
				v = 255 - v
			}
			img.Set(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	return buf.Bytes()
}

func craftPNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})

	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB

	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdr)))
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])

	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdr[:])
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())

	return buf.Bytes()
}
