package media

import (
	"image"
	"image/color"
)

// gifQuantizer maps straight RGB colours onto one animation-wide palette.
// Nearest-colour answers are memoised per RGB 5-5-5 bin (0 means not yet
// computed, else index+1), so each bin pays the 256-entry search at most once
// and frames with few colours never fill the table.
type gifQuantizer struct {
	palette     color.Palette
	rgb         [256][3]int32
	opaque      int // palette[:opaque] are the searchable colours
	transparent int // palette index for alpha < 128, or -1
	lut         [1 << 15]uint16
}

// newGIFQuantizer builds the palette from the opaque colours (at most 256, or
// 255 with transparent) and appends a fully transparent entry when asked, so
// gif.EncodeAll finds it and writes it as the frame's transparent index.
func newGIFQuantizer(colors []color.RGBA, transparent bool) *gifQuantizer {
	q := &gifQuantizer{palette: make(color.Palette, 0, len(colors)+1), opaque: len(colors), transparent: -1}
	for i, c := range colors {
		q.palette = append(q.palette, c)
		q.rgb[i] = [3]int32{int32(c.R), int32(c.G), int32(c.B)}
	}
	if transparent || len(colors) == 0 {
		q.transparent = len(q.palette)
		q.palette = append(q.palette, color.RGBA{})
	}

	return q
}

// nearest finds the opaque palette entry closest (squared RGB distance) to
// the centre of bin key and caches it. With no opaque colours it returns 0,
// the transparent entry.
func (q *gifQuantizer) nearest(key int) uint8 {
	centre := [3]int32{int32(key>>10)<<3 | 4, int32(key>>5&31)<<3 | 4, int32(key&31)<<3 | 4}
	best, bestDist := 0, int32(1<<30)
	for i, p := range q.rgb[:q.opaque] {
		dr, dg, db := centre[0]-p[0], centre[1]-p[1], centre[2]-p[2]
		if d := dr*dr + dg*dg + db*db; d < bestDist {
			best, bestDist = i, d
		}
	}
	q.lut[key] = uint16(best + 1)

	return uint8(best)
}

// dither maps src onto dst with Floyd-Steinberg error diffusion. Pixels with
// alpha < 128 become the transparent index and neither take nor spread error.
// Error is kept x16 in two rolling rows (index x+1 is column x), so extra
// memory is O(width). src and dst must share bounds starting at (0, 0), and
// dst must use q.palette.
func (q *gifQuantizer) dither(dst *image.Paletted, src *image.RGBA) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	cur := make([][3]int32, w+2)
	next := make([][3]int32, w+2)

	for y := range h {
		clear(next)
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		out := dst.Pix[y*dst.Stride : y*dst.Stride+w]

		for x := range out {
			px := row[x*4 : x*4+4]
			if px[3] < 128 && q.transparent >= 0 {
				out[x] = uint8(q.transparent)
				continue
			}

			c := unpremultiply(px)
			for k, e := range cur[x+1] {
				c[k] = min(max(c[k]+e/16, 0), 255)
			}
			key := rgb555(c)
			idx := uint8(q.lut[key] - 1)
			if q.lut[key] == 0 {
				idx = q.nearest(key)
			}
			out[x] = idx

			chosen := &q.rgb[idx]
			right, below := &cur[x+2], next[x:x+3]
			for k := range 3 {
				e := c[k] - chosen[k]
				right[k] += e * 7
				below[0][k] += e * 3
				below[1][k] += e * 5
				below[2][k] += e
			}
		}
		cur, next = next, cur
	}
}

// unpremultiply returns the straight RGB of a premultiplied RGBA pixel.
// Opaque pixels, the common case, skip the three divisions.
func unpremultiply(px []byte) [3]int32 {
	a := int32(px[3])
	switch a {
	case 255:
		return [3]int32{int32(px[0]), int32(px[1]), int32(px[2])}
	case 0:
		return [3]int32{}
	}

	return [3]int32{int32(px[0]) * 255 / a, int32(px[1]) * 255 / a, int32(px[2]) * 255 / a}
}

// rgb555 is the 15-bit bin key of a straight RGB colour with 0-255 channels.
func rgb555(c [3]int32) int { return int(c[0]>>3)<<10 | int(c[1]>>3)<<5 | int(c[2]>>3) }
