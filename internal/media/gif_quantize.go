package media

import (
	"image"
	"image/color"
)

// The GIF palette is a fixed 6x7x6 RGB cube (252 colours, green gets the
// extra level because the eye is most sensitive to it) plus one transparent
// entry. A fixed cube maps a colour to its index arithmetically, where
// image/draw's FloydSteinberg searches all 256 entries per pixel, which is
// far too slow for 150M-pixel animations.
const (
	cubeR, cubeG, cubeB = 6, 7, 6
	gifTransparentIndex = cubeR * cubeG * cubeB
)

var gifPalette = buildGIFPalette()

func buildGIFPalette() color.Palette {
	p := make(color.Palette, 0, gifTransparentIndex+1)
	for r := range cubeR {
		for g := range cubeG {
			for b := range cubeB {
				p = append(p, color.RGBA{R: cubeValue(r, cubeR), G: cubeValue(g, cubeG), B: cubeValue(b, cubeB), A: 255})
			}
		}
	}

	return append(p, color.RGBA{})
}

func cubeValue(level, levels int) uint8 { return uint8(level * 255 / (levels - 1)) }

func cubeLevel(v int32, levels int) int { return (int(v)*(levels-1) + 127) / 255 }

// quantizeFloydSteinberg maps src onto dst's gifPalette with Floyd-Steinberg
// error diffusion. Pixels with alpha < 128 become the transparent index and
// neither take nor spread error; others are un-premultiplied first. Error is
// kept x16 in two rolling rows, so extra memory is O(width). src and dst must
// share bounds starting at (0, 0).
func quantizeFloydSteinberg(dst *image.Paletted, src *image.RGBA) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	cur := make([]int32, (w+2)*3)
	next := make([]int32, (w+2)*3)

	for y := range h {
		clear(next)
		for x := range w {
			px := src.Pix[y*src.Stride+x*4:]
			di := y*dst.Stride + x
			if px[3] < 128 {
				dst.Pix[di] = gifTransparentIndex
				continue
			}

			var c [3]int32
			for k := range 3 {
				v := int32(px[k])*255/int32(px[3]) + cur[(x+1)*3+k]/16
				c[k] = min(max(v, 0), 255)
			}

			r, g, b := cubeLevel(c[0], cubeR), cubeLevel(c[1], cubeG), cubeLevel(c[2], cubeB)
			dst.Pix[di] = uint8((r*cubeG+g)*cubeB + b)

			chosen := [3]int32{int32(cubeValue(r, cubeR)), int32(cubeValue(g, cubeG)), int32(cubeValue(b, cubeB))}
			for k := range 3 {
				e := c[k] - chosen[k]
				cur[(x+2)*3+k] += e * 7
				next[x*3+k] += e * 3
				next[(x+1)*3+k] += e * 5
				next[(x+2)*3+k] += e
			}
		}
		cur, next = next, cur
	}
}
