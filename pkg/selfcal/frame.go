// Package selfcal measures a game camera's mouse gain on the spot, at the
// start of a run, with nothing but the screen: no route map, no model.
//
// The yaw is measured by turning the camera a whole circle. A third-person
// camera orbits the character, so a small turn shifts near things less
// than far ones and no single shift says how far the view turned; but a
// whole turn brings the camera back to the very pose it started from, and
// that frame is the first one again whatever the scene's depth or the
// field of view. The mouse pixels sent between the two are 360 degrees.
// The closure is found coarsely while turning, then refined on settled
// frames: a few poses around it, each frame's shift from the first one
// measured, and the line through them taken at zero shift.
//
// The pitch cannot turn a circle (it stops at the top and the bottom), so
// only its direction is measured: which way the view moves for a positive
// mouse dy. Its gain follows the yaw's by the ratio the profile or the
// recipe gives (in-game sensitivity and the mouse's DPI scale both axes).
package selfcal

import (
	"image"
	"math"
)

// Gray is a frame shrunk to a small grayscale image for comparison, with
// a weight per pixel: 0 for the boxes left out (the HUD, the character),
// which a turn does not move with the scene.
type Gray struct {
	W, H int
	Pix  []float32
	Mask []bool // true where the pixel counts
}

// grayWidth is the width frames are compared at: enough detail to measure
// a shift to a tenth of a pixel, small enough to search a wide window in
// milliseconds.
const grayWidth = 320

// NewGray shrinks img to grayWidth pixels wide (box filter) and leaves out
// masks, given in the coordinates of a client of size client (the recipe's
// client_size; zero means img's own size).
func NewGray(img image.Image, client image.Point, masks []image.Rectangle) *Gray {
	b := img.Bounds()
	w := grayWidth
	if b.Dx() < w {
		w = b.Dx()
	}
	h := int(math.Round(float64(b.Dy()) * float64(w) / float64(b.Dx())))
	g := &Gray{W: w, H: h, Pix: make([]float32, w*h), Mask: make([]bool, w*h)}
	sx, sy := float64(b.Dx())/float64(w), float64(b.Dy())/float64(h)
	for y := 0; y < h; y++ {
		y0, y1 := b.Min.Y+int(float64(y)*sy), b.Min.Y+int(float64(y+1)*sy)
		for x := 0; x < w; x++ {
			x0, x1 := b.Min.X+int(float64(x)*sx), b.Min.X+int(float64(x+1)*sx)
			// up to 4×4 samples of the box: a 2560-wide frame is 8 pixels a box
			stepX, stepY := max(1, (x1-x0)/4), max(1, (y1-y0)/4)
			var sum float64
			n := 0
			for yy := y0; yy < max(y1, y0+1); yy += stepY {
				for xx := x0; xx < max(x1, x0+1); xx += stepX {
					sum += luma(img, xx, yy)
					n++
				}
			}
			g.Pix[y*w+x] = float32(sum / float64(n))
			g.Mask[y*w+x] = true
		}
	}
	if client.X <= 0 || client.Y <= 0 {
		client = b.Size()
	}
	fx, fy := float64(w)/float64(client.X), float64(h)/float64(client.Y)
	for _, m := range masks {
		x0, y0 := int(math.Floor(float64(m.Min.X)*fx)), int(math.Floor(float64(m.Min.Y)*fy))
		x1, y1 := int(math.Ceil(float64(m.Max.X)*fx)), int(math.Ceil(float64(m.Max.Y)*fy))
		for y := max(y0, 0); y < min(y1, h); y++ {
			for x := max(x0, 0); x < min(x1, w); x++ {
				g.Mask[y*w+x] = false
			}
		}
	}
	return g
}

// luma is the pixel's brightness, 0–255, read straight from the pixels of
// the frame types captures come in.
func luma(img image.Image, x, y int) float64 {
	switch m := img.(type) {
	case *image.RGBA:
		i := m.PixOffset(x, y)
		return 0.299*float64(m.Pix[i]) + 0.587*float64(m.Pix[i+1]) + 0.114*float64(m.Pix[i+2])
	case *image.NRGBA:
		i := m.PixOffset(x, y)
		return 0.299*float64(m.Pix[i]) + 0.587*float64(m.Pix[i+1]) + 0.114*float64(m.Pix[i+2])
	case *image.Gray:
		return float64(m.Pix[m.PixOffset(x, y)])
	}
	r, g, b, _ := img.At(x, y).RGBA()
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 257
}

// half is g at half the size, a pixel counting when all four did.
func (g *Gray) half() *Gray {
	w, h := g.W/2, g.H/2
	o := &Gray{W: w, H: h, Pix: make([]float32, w*h), Mask: make([]bool, w*h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := 2*y*g.W + 2*x
			o.Pix[y*w+x] = (g.Pix[i] + g.Pix[i+1] + g.Pix[i+g.W] + g.Pix[i+g.W+1]) / 4
			o.Mask[y*w+x] = g.Mask[i] && g.Mask[i+1] && g.Mask[i+g.W] && g.Mask[i+g.W+1]
		}
	}
	return o
}

// Shift is where a frame's content sits relative to a reference frame:
// cur(x, y) ≈ ref(x-DX, y-DY), in pixels of the comparison width, and the
// normalized cross-correlation there (1 is the same picture).
type Shift struct {
	DX, DY float64
	NCC    float64
	// Edge says the best shift lies on the border of the window searched:
	// the true one may be beyond it.
	Edge bool
}

// minOverlap is the share of counting pixels a shift must keep to be
// judged at all.
const minOverlap = 0.4

// ncc is the normalized cross-correlation of cur against ref shifted by
// (dx, dy), over the pixels both count; ok is false when too few overlap
// or the overlap has no texture.
func ncc(ref, cur *Gray, dx, dy int) (float64, bool) {
	var n, sa, sb, saa, sbb, sab float64
	for y := max(0, dy); y < min(cur.H, ref.H+dy); y++ {
		ry := y - dy
		for x := max(0, dx); x < min(cur.W, ref.W+dx); x++ {
			rx := x - dx
			i, j := y*cur.W+x, ry*ref.W+rx
			if !cur.Mask[i] || !ref.Mask[j] {
				continue
			}
			a, b := float64(ref.Pix[j]), float64(cur.Pix[i])
			n++
			sa += a
			sb += b
			saa += a * a
			sbb += b * b
			sab += a * b
		}
	}
	if n < minOverlap*float64(cur.W*cur.H) {
		return 0, false
	}
	va, vb := saa-sa*sa/n, sbb-sb*sb/n
	if va <= n*1e-6 || vb <= n*1e-6 {
		return 0, false
	}
	return (sab - sa*sb/n) / math.Sqrt(va*vb), true
}

// Match finds where cur's content sits relative to ref within ±maxDX and
// ±maxDY pixels: a search at half size, refined at full size around its
// best, to a tenth of a pixel by a parabola through the neighbours.
func Match(ref, cur *Gray, maxDX, maxDY int) Shift {
	hr, hc := ref.half(), cur.half()
	best, bx, by := -2.0, 0, 0
	for dy := -maxDY / 2; dy <= maxDY/2; dy++ {
		for dx := -maxDX / 2; dx <= maxDX/2; dx++ {
			if v, ok := ncc(hr, hc, dx, dy); ok && v > best {
				best, bx, by = v, dx, dy
			}
		}
	}
	if best < -1 {
		return Shift{NCC: 0, Edge: true}
	}
	// full size, ±2 around the half-size best
	type key struct{ x, y int }
	score := map[key]float64{}
	best, fx, fy := -2.0, 2*bx, 2*by
	for dy := 2*by - 2; dy <= 2*by+2; dy++ {
		for dx := 2*bx - 2; dx <= 2*bx+2; dx++ {
			if abs(dx) > maxDX || abs(dy) > maxDY {
				continue
			}
			if v, ok := ncc(ref, cur, dx, dy); ok {
				score[key{dx, dy}] = v
				if v > best {
					best, fx, fy = v, dx, dy
				}
			}
		}
	}
	if best < -1 {
		return Shift{NCC: 0, Edge: true}
	}
	at := func(dx, dy int) (float64, bool) {
		if v, ok := score[key{dx, dy}]; ok {
			return v, true
		}
		return ncc(ref, cur, dx, dy)
	}
	s := Shift{DX: float64(fx), DY: float64(fy), NCC: best, Edge: abs(fx) >= maxDX || abs(fy) >= maxDY}
	if l, ok1 := at(fx-1, fy); ok1 {
		if r, ok2 := at(fx+1, fy); ok2 {
			s.DX += vertex(l, best, r)
		}
	}
	if u, ok1 := at(fx, fy-1); ok1 {
		if d, ok2 := at(fx, fy+1); ok2 {
			s.DY += vertex(u, best, d)
		}
	}
	return s
}

// vertex is the offset, within ±0.5, of the peak of the parabola through
// three equally spaced values whose middle one is the largest.
func vertex(l, c, r float64) float64 {
	den := l - 2*c + r
	if den >= 0 {
		return 0
	}
	return math.Max(-0.5, math.Min(0.5, 0.5*(l-r)/den))
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
