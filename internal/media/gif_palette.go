package media

import (
	"cmp"
	"image"
	"image/color"
	"slices"
)

// gifSampleBudget caps how many pixels feed the palette histogram, so palette
// time stays bounded however long the animation is. Memory is flat anyway:
// the histogram has one bin per RGB 5-5-5 colour.
const gifSampleBudget = 1 << 20

// colorHistogram counts sampled opaque canvas pixels in RGB 5-5-5 bins. Bins
// keep exact channel sums, so a palette entry is the true mean of its pixels
// rather than a bin centre. Transparency is checked on every pixel, sampled
// or not, because a missed transparent pixel would have no palette index.
type colorHistogram struct {
	bins        [1 << 15]histBin
	stride      int
	countdown   int
	samples     int
	transparent bool
}

type histBin struct{ n, r, g, b uint64 }

// histItem is one occupied bin seen as a weighted point at its mean colour.
type histItem struct {
	key  int
	n    float64
	mean [3]float64
}

// paletteBox is a run of histItems plus the stats median cut needs: the
// summed squared error decides which box splits next, axis is the channel
// with the largest error and mean is the box's palette colour.
type paletteBox struct {
	items []histItem
	sse   float64
	axis  int
	mean  [3]float64
}

// newColorHistogram samples every stride-th pixel of a pixels-long flat scan
// over all frames. The stride is made coprime with the canvas width so the
// samples walk through every column instead of repeating a few of them.
func newColorHistogram(pixels, width int) *colorHistogram {
	stride := max(1, pixels/gifSampleBudget)
	for gcd(stride, width) != 1 {
		stride++
	}

	return &colorHistogram{stride: stride, countdown: 1}
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}

	return a
}

// add scans one composited canvas. Pixels with alpha < 128 only set the
// transparent flag; the first opaque pixel is always sampled so a mostly
// transparent animation still gets at least one real colour.
func (h *colorHistogram) add(canvas *image.RGBA) {
	w := canvas.Rect.Dx() * 4
	for y := range canvas.Rect.Dy() {
		row := canvas.Pix[y*canvas.Stride : y*canvas.Stride+w]
		for i := 0; i < w; i += 4 {
			h.countdown--
			if row[i+3] < 128 {
				h.transparent = true
				continue
			}
			if h.countdown > 0 && h.samples > 0 {
				continue
			}

			h.countdown = h.stride
			h.samples++
			c := unpremultiply(row[i:])
			b := &h.bins[rgb555(c)]
			b.n++
			b.r, b.g, b.b = b.r+uint64(c[0]), b.g+uint64(c[1]), b.b+uint64(c[2])
		}
	}
}

// quantizer turns the histogram into a gifQuantizer, leaving one of the 256
// GIF palette slots for the transparent index when any pixel needed it.
func (h *colorHistogram) quantizer() *gifQuantizer {
	maxColors := 256
	if h.transparent {
		maxColors--
	}

	return newGIFQuantizer(h.medianCut(maxColors), h.transparent)
}

// medianCut starts with one box holding every occupied bin and keeps
// splitting the box with the largest squared error at the weighted median of
// its widest channel, until there are maxColors boxes or none can split.
// Ties sort by bin key, so the palette is deterministic.
func (h *colorHistogram) medianCut(maxColors int) []color.RGBA {
	var items []histItem
	for key, b := range h.bins {
		if b.n > 0 {
			n := float64(b.n)
			items = append(items, histItem{key, n, [3]float64{float64(b.r) / n, float64(b.g) / n, float64(b.b) / n}})
		}
	}
	if len(items) == 0 {
		return nil
	}

	boxes := []paletteBox{newPaletteBox(items)}
	for len(boxes) < maxColors {
		i := -1
		for j, b := range boxes {
			if b.sse > 0 && (i < 0 || b.sse > boxes[i].sse) {
				i = j
			}
		}
		if i < 0 {
			break
		}

		lo, hi := boxes[i].split()
		boxes[i] = lo
		boxes = append(boxes, hi)
	}

	colors := make([]color.RGBA, len(boxes))
	for i, b := range boxes {
		colors[i] = color.RGBA{R: roundByte(b.mean[0]), G: roundByte(b.mean[1]), B: roundByte(b.mean[2]), A: 255}
	}

	return colors
}

// newPaletteBox computes the weighted mean and per-channel squared error of
// items. A single-item box gets sse 0, so it is never chosen to split.
func newPaletteBox(items []histItem) paletteBox {
	var n float64
	var s1, s2 [3]float64
	for _, it := range items {
		n += it.n
		for k, v := range it.mean {
			s1[k] += it.n * v
			s2[k] += it.n * v * v
		}
	}

	box := paletteBox{items: items}
	best := 0.0
	for k := range 3 {
		box.mean[k] = s1[k] / n
		if len(items) < 2 {
			continue
		}
		e := s2[k] - s1[k]*s1[k]/n
		box.sse += e
		if e > best {
			best, box.axis = e, k
		}
	}

	return box
}

// split sorts the box along its widest channel and cuts it where the running
// pixel count first reaches half, keeping at least one item on each side.
func (b paletteBox) split() (paletteBox, paletteBox) {
	slices.SortFunc(b.items, func(x, y histItem) int {
		return cmp.Or(cmp.Compare(x.mean[b.axis], y.mean[b.axis]), cmp.Compare(x.key, y.key))
	})

	var total, run float64
	for _, it := range b.items {
		total += it.n
	}
	m := 1
	for m < len(b.items)-1 {
		run += b.items[m-1].n
		if run >= total/2 {
			break
		}
		m++
	}

	return newPaletteBox(b.items[:m]), newPaletteBox(b.items[m:])
}

func roundByte(v float64) uint8 { return uint8(min(max(v+0.5, 0), 255)) }
