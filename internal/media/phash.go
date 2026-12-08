package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"math/bits"
	"strconv"

	"github.com/flantig/AniDay2/submitapi"
	_ "golang.org/x/image/webp"
)

type ImageInfo struct {
	SHA256      string
	PHashHex    string
	Width       int
	Height      int
	Ext         string
	ContentType string
}

// AnalyzeImage rejects animated WebP with ErrAnimatedWebP, then checks the
// header dimensions against submitapi.MaxImagePixels (40M) and MaxImageSide
// before a full decode to guard against decompression bombs. It decodes the
// first frame only (GIF and APNG included) and computes raw-byte SHA-256 and a
// 9x8 area-averaged dHash. PHashHex is stored as 16 lowercase hex chars to
// stay bit-compatible with aniday-backfill and avoid SQLite int64 overflow.
func AnalyzeImage(data []byte) (ImageInfo, error) {
	if len(data) == 0 {
		return ImageInfo{}, errors.New("media: empty image data")
	}
	if isAnimatedWebP(data) {
		return ImageInfo{}, ErrAnimatedWebP
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return ImageInfo{}, fmt.Errorf("media: decode image config: %w", err)
	}

	if cfg.Width <= 0 || cfg.Height <= 0 {
		return ImageInfo{}, fmt.Errorf("media: invalid dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > submitapi.MaxImagePixels {
		return ImageInfo{}, fmt.Errorf("media: image %dx%d exceeds pixel limit", cfg.Width, cfg.Height)
	}
	if cfg.Width > submitapi.MaxImageSide || cfg.Height > submitapi.MaxImageSide {
		return ImageInfo{}, fmt.Errorf("media: image %dx%d exceeds side limit", cfg.Width, cfg.Height)
	}

	ext, contentType, ok := formatMeta(format)
	if !ok {
		return ImageInfo{}, fmt.Errorf("media: unsupported image format %q", format)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ImageInfo{}, fmt.Errorf("media: decode image: %w", err)
	}

	sum := sha256.Sum256(data)
	dhash := computeDHash(img)

	return ImageInfo{
		SHA256:      hex.EncodeToString(sum[:]),
		PHashHex:    fmt.Sprintf("%016x", dhash),
		Width:       cfg.Width,
		Height:      cfg.Height,
		Ext:         ext,
		ContentType: contentType,
	}, nil
}

// HammingHex computes the bitwise Hamming distance between two 16-char hex
// 64-bit perceptual hashes using bits.OnesCount64(va ^ vb). Rejects inputs
// whose length is not 16 or that fail base-16 uint64 parsing.
func HammingHex(a, b string) (int, error) {
	if len(a) != 16 || len(b) != 16 {
		return 0, fmt.Errorf("media: expected 16-char hex hashes, got %d and %d", len(a), len(b))
	}

	va, err := strconv.ParseUint(a, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("media: parse hash a: %w", err)
	}

	vb, err := strconv.ParseUint(b, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("media: parse hash b: %w", err)
	}

	return bits.OnesCount64(va ^ vb), nil
}

// computeDHash builds a 64-bit horizontal gradient difference hash over a 9x8
// area-averaged grayscale grid, setting bit y*8+x when cell (x, y) is darker
// than its right neighbor (x+1, y).
func computeDHash(img image.Image) uint64 {
	grid := downsampleGrayscale9x8(img)

	var hash uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			if grid[y][x] < grid[y][x+1] {
				hash |= 1 << uint(y*8+x)
			}
		}
	}

	return hash
}

// downsampleGrayscale9x8 area-averages the entire image into an 8x9 Rec.601
// luma grid using exact fractional pixel overlap weights. Handles sub-images
// with non-zero Bounds().Min offsets cleanly.
func downsampleGrayscale9x8(img image.Image) [8][9]float64 {
	bounds := img.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()

	var grid [8][9]float64
	if srcW <= 0 || srcH <= 0 {
		return grid
	}

	const (
		dstW = 9.0
		dstH = 8.0
	)

	for dy := 0; dy < 8; dy++ {
		y0 := float64(dy) * float64(srcH) / dstH
		y1 := float64(dy+1) * float64(srcH) / dstH
		pyStart := int(math.Floor(y0))
		pyEnd := int(math.Ceil(y1))
		if pyEnd > srcH {
			pyEnd = srcH
		}

		for dx := 0; dx < 9; dx++ {
			x0 := float64(dx) * float64(srcW) / dstW
			x1 := float64(dx+1) * float64(srcW) / dstW
			pxStart := int(math.Floor(x0))
			pxEnd := int(math.Ceil(x1))
			if pxEnd > srcW {
				pxEnd = srcW
			}

			var sum, weight float64
			for py := pyStart; py < pyEnd; py++ {
				wy := math.Min(y1, float64(py+1)) - math.Max(y0, float64(py))
				if wy <= 0 {
					continue
				}

				for px := pxStart; px < pxEnd; px++ {
					wx := math.Min(x1, float64(px+1)) - math.Max(x0, float64(px))
					if wx <= 0 {
						continue
					}

					r, g, b, _ := img.At(bounds.Min.X+px, bounds.Min.Y+py).RGBA()
					luma := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
					w := wx * wy
					sum += luma * w
					weight += w
				}
			}

			if weight > 0 {
				grid[dy][dx] = sum / weight
			}
		}
	}

	return grid
}

func formatMeta(format string) (ext, contentType string, ok bool) {
	switch format {
	case "jpeg":
		return ".jpg", "image/jpeg", true
	case "png":
		return ".png", "image/png", true
	case "gif":
		return ".gif", "image/gif", true
	case "webp":
		return ".webp", "image/webp", true
	default:
		return "", "", false
	}
}
