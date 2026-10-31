package harness

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
)

// The map stitch measures how far the game's full-screen map moved between
// two frames taken at one zoom, so a world_map is assembled from measured
// offsets, never from the drag the harness asked for: a map clamps at its
// edges and may pan more or less than the cursor moved. At one zoom a pan
// is a pure translation, which zero-mean normalized cross-correlation of
// the two map areas finds exhaustively on a coarse copy and refines on the
// full frames. It is plain Go, deterministic and needs no template file in
// the recipe (Maa's TemplateMatch would need one under image/, which it
// caches by name for a resource's lifetime).

// Translation limits.
const (
	// stitchCoarseSide is the long side of the coarsest pyramid level.
	stitchCoarseSide = 96
	// stitchMinOverlap is the least fraction of each side two frames
	// must share for their correlation to count.
	stitchMinOverlap = 0.25
	// stitchCandidates are the coarse peaks refined to full resolution.
	stitchCandidates = 6
	// stitchDistinct separates two full-resolution peaks: another peak
	// farther away that also clears the threshold makes a step ambiguous.
	stitchDistinct = 4
	// stitchMinStd is the least grey-level deviation of an overlap; a flat
	// one (open sea, a blank loading screen) measures nothing.
	stitchMinStd = 2.0
)

// plane is a grey-level image.
type plane struct {
	w, h int
	p    []float32
}

func grayPlane(img image.Image, r image.Rectangle) plane {
	out := plane{w: r.Dx(), h: r.Dy(), p: make([]float32, r.Dx()*r.Dy())}
	if rgba, ok := img.(*image.RGBA); ok {
		for y := 0; y < out.h; y++ {
			for x := 0; x < out.w; x++ {
				px := rgba.Pix[rgba.PixOffset(r.Min.X+x, r.Min.Y+y):]
				out.p[y*out.w+x] = float32(0.299*float64(px[0]) + 0.587*float64(px[1]) + 0.114*float64(px[2]))
			}
		}
		return out
	}
	for y := 0; y < out.h; y++ {
		for x := 0; x < out.w; x++ {
			cr, cg, cb, _ := img.At(r.Min.X+x, r.Min.Y+y).RGBA()
			out.p[y*out.w+x] = float32(0.299*float64(cr>>8) + 0.587*float64(cg>>8) + 0.114*float64(cb>>8))
		}
	}
	return out
}

// half averages 2×2 blocks.
func (a plane) half() plane {
	out := plane{w: a.w / 2, h: a.h / 2}
	out.p = make([]float32, out.w*out.h)
	for y := 0; y < out.h; y++ {
		for x := 0; x < out.w; x++ {
			i := 2*y*a.w + 2*x
			out.p[y*out.w+x] = (a.p[i] + a.p[i+1] + a.p[i+a.w] + a.p[i+a.w+1]) / 4
		}
	}
	return out
}

// ncc correlates a with b shifted by (dx, dy), b(x+dx, y+dy) against
// a(x, y), over their overlap. It reports false when the overlap is below
// the minimum or flat.
func ncc(a, b plane, dx, dy int) (float64, bool) {
	x0, x1 := max(0, -dx), min(a.w, b.w-dx)
	y0, y1 := max(0, -dy), min(a.h, b.h-dy)
	minW, minH := int(math.Ceil(stitchMinOverlap*float64(a.w))), int(math.Ceil(stitchMinOverlap*float64(a.h)))
	if x1-x0 < max(2, minW) || y1-y0 < max(2, minH) {
		return 0, false
	}
	var sa, sb, saa, sbb, sab float64
	for y := y0; y < y1; y++ {
		ia, ib := y*a.w, (y+dy)*b.w+dx
		for x := x0; x < x1; x++ {
			u, v := float64(a.p[ia+x]), float64(b.p[ib+x])
			sa, sb, saa, sbb, sab = sa+u, sb+v, saa+u*u, sbb+v*v, sab+u*v
		}
	}
	n := float64((x1 - x0) * (y1 - y0))
	va, vb := n*saa-sa*sa, n*sbb-sb*sb
	if va <= 0 || vb <= 0 || math.Sqrt(va)/n < stitchMinStd || math.Sqrt(vb)/n < stitchMinStd {
		return 0, false
	}
	return (n*sab - sa*sb) / math.Sqrt(va*vb), true
}

// Shift is a measured translation: content at a's pixel q is at b's q+DX,DY.
type Shift struct {
	DX, DY int
	// Score is the full-resolution correlation; Runner is the best score
	// of a distinct other peak (0 when none counted).
	Score, Runner float64
}

// measureShift finds the translation between two map areas of one size.
// It refuses (an error) when no shift reaches min or two distinct shifts
// do: an unmeasurable pan is never guessed.
func measureShift(a, b plane, min float64) (Shift, error) {
	levels := []([2]plane){{a, b}}
	for l := levels[len(levels)-1]; max(l[0].w, l[0].h) > stitchCoarseSide && l[0].w >= 16 && l[0].h >= 16; l = levels[len(levels)-1] {
		levels = append(levels, [2]plane{l[0].half(), l[1].half()})
	}
	top := levels[len(levels)-1]
	type peak struct {
		dx, dy int
		s      float64
	}
	var coarse []peak
	for dy := -top[0].h; dy <= top[0].h; dy++ {
		for dx := -top[0].w; dx <= top[0].w; dx++ {
			if s, ok := ncc(top[0], top[1], dx, dy); ok {
				coarse = append(coarse, peak{dx, dy, s})
			}
		}
	}
	sort.Slice(coarse, func(i, j int) bool { return coarse[i].s > coarse[j].s })
	var seeds []peak
	for _, p := range coarse {
		if len(seeds) == stitchCandidates {
			break
		}
		near := false
		for _, q := range seeds {
			near = near || abs(p.dx-q.dx) <= 2 && abs(p.dy-q.dy) <= 2
		}
		if !near {
			seeds = append(seeds, p)
		}
	}
	var fine []peak
	for _, p := range seeds {
		dx, dy, s := p.dx, p.dy, p.s
		for l := len(levels) - 2; l >= 0; l-- {
			best := peak{s: -2}
			for ey := -2; ey <= 2; ey++ {
				for ex := -2; ex <= 2; ex++ {
					if v, ok := ncc(levels[l][0], levels[l][1], 2*dx+ex, 2*dy+ey); ok && v > best.s {
						best = peak{2*dx + ex, 2*dy + ey, v}
					}
				}
			}
			if best.s < -1 {
				s = -2
				break
			}
			dx, dy, s = best.dx, best.dy, best.s
		}
		if s >= -1 {
			fine = append(fine, peak{dx, dy, s})
		}
	}
	if len(fine) == 0 {
		return Shift{}, fmt.Errorf("the two frames share no textured overlap of at least %.0f%% a side", 100*stitchMinOverlap)
	}
	sort.Slice(fine, func(i, j int) bool { return fine[i].s > fine[j].s })
	best := Shift{DX: fine[0].dx, DY: fine[0].dy, Score: fine[0].s}
	for _, p := range fine[1:] {
		if abs(p.dx-best.DX) > stitchDistinct || abs(p.dy-best.DY) > stitchDistinct {
			best.Runner = p.s
			break
		}
	}
	if best.Score < min {
		return best, fmt.Errorf("the best shift (%d, %d) correlates %.3f, below %.2f", best.DX, best.DY, best.Score, min)
	}
	if best.Runner >= min {
		return best, fmt.Errorf("ambiguous: shifts (%d, %d) at %.3f and another at %.3f both clear %.2f (a repeating texture)", best.DX, best.DY, best.Score, best.Runner, min)
	}
	return best, nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// stitchFrame is one frame's map area placed on the canvas: Origin is
// where its top-left pixel lands, relative to the first frame's.
type stitchFrame struct {
	img    image.Image
	roi    image.Rectangle
	Origin image.Point
}

// composeCanvas paints the frames' map areas in order, each pixel from the
// first frame that covered it, on black where none did, and returns the
// canvas, the first frame's origin on it and the covered fraction.
func composeCanvas(frames []stitchFrame, maxSide int) (*image.RGBA, image.Point, float64, error) {
	var bounds image.Rectangle
	for i, f := range frames {
		r := image.Rectangle{Min: f.Origin, Max: f.Origin.Add(f.roi.Size())}
		if i == 0 {
			bounds = r
		} else {
			bounds = bounds.Union(r)
		}
	}
	if bounds.Dx() > maxSide || bounds.Dy() > maxSide {
		return nil, image.Point{}, 0, fmt.Errorf("the stitched map would be %dx%d, over %d px a side", bounds.Dx(), bounds.Dy(), maxSide)
	}
	canvas := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{A: 255}}, image.Point{}, draw.Src)
	covered := make([]bool, bounds.Dx()*bounds.Dy())
	count := 0
	for _, f := range frames {
		at := f.Origin.Sub(bounds.Min)
		for y := 0; y < f.roi.Dy(); y++ {
			for x := 0; x < f.roi.Dx(); x++ {
				i := (at.Y+y)*bounds.Dx() + at.X + x
				if covered[i] {
					continue
				}
				covered[i] = true
				count++
				canvas.Set(at.X+x, at.Y+y, f.img.At(f.roi.Min.X+x, f.roi.Min.Y+y))
			}
		}
	}
	return canvas, bounds.Min.Mul(-1), float64(count) / float64(len(covered)), nil
}
