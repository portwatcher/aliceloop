package maaext

import (
	"image"
	"image/draw"
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/fight"
)

// markerEye finds the selected target's mark on a frame (a combat block's
// marker: a name plate or a bar over its head) and gives its bearing. With
// several marks in sight it stays on the one it followed.
type markerEye struct {
	m      fight.Marker
	client [2]int
	x, y   float64
	has    bool
}

func newMarkerEye(m *fight.Marker, client []int) *markerEye {
	if m == nil {
		return nil
	}
	e := &markerEye{m: *m}
	if len(client) == 2 {
		e.client = [2]int{client[0], client[1]}
	}
	return e
}

// bearing is the mark's place on img as degrees off the screen's centre
// (yaw to the right) and below the line the mark is held at (pitch).
func (e *markerEye) bearing(img image.Image) (yaw, pitch float64, ok bool) {
	return e.bearingUnder(img, nil, false)
}

// bearingUnder is bearing on a frame a detector looked at (gated): only a
// mark under one of the enemies' plates counts, so red text, a chat line
// or the ground in the mark's colour is not the target (live, 2026-11-17:
// the camera followed them). The mark followed stays one for the frames
// the detector misses its plate on, while it keeps its place.
func (e *markerEye) bearingUnder(img image.Image, plates []image.Rectangle, gated bool) (yaw, pitch float64, ok bool) {
	rgba := asRGBA(img)
	b := rgba.Bounds()
	w, h := b.Dx(), b.Dy()
	if e.client == [2]int{} {
		e.client = [2]int{w, h}
	}
	marks := e.marks(rgba)
	if gated {
		kept := marks[:0]
		for _, m := range marks {
			if underPlate(m, plates) || e.has && math.Hypot(m.X-e.x, m.Y-e.y) <= 0.03*float64(w) {
				kept = append(kept, m)
			}
		}
		marks = kept
	}
	i := largest(marks, float64(w)/2)
	if i < 0 {
		e.has = false
		return 0, 0, false
	}
	x, y := marks[i].X, marks[i].Y
	if e.has {
		// the mark nearest the one followed, unless that one is gone: the
		// nearest the centre is another enemy's when two stand close
		best := math.Inf(1)
		for _, m := range marks {
			if d := math.Hypot(m.X-e.x, m.Y-e.y); d < best && d <= 0.15*float64(w) {
				best, x, y = d, m.X, m.Y
			}
		}
	}
	e.x, e.y, e.has = x, y, true
	focal := float64(w) / 2 / math.Tan(e.m.HFOVDeg*math.Pi/360)
	yaw = math.Atan((x-float64(w)/2)/focal) * 180 / math.Pi
	if e.m.AimY > 0 {
		pitch = math.Atan((y-e.m.AimY*float64(h))/focal) * 180 / math.Pi
	}
	return yaw, pitch, true
}

// marks are the patches of the marker's colour in its boxes, outside its
// ignored boxes, of at least its least pixels.
func (e *markerEye) marks(img *image.RGBA) []mark {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	ignore := make([]image.Rectangle, len(e.m.Ignore))
	for i, box := range e.m.Ignore {
		ignore[i] = e.scale(box, w, h)
	}
	ignored := func(x, y int) bool {
		for _, r := range ignore {
			if image.Pt(x, y).In(r) {
				return true
			}
		}
		return false
	}
	var runs []run
	for _, box := range e.m.Boxes {
		runs = appendRuns(runs, img, e.scale(box, w, h), e.m.Color, ignored)
	}
	all := blobs(runs, e.m.Min)
	maxH := float64(e.m.MaxHeight) * float64(h) / float64(e.client[1])
	out := all[:0]
	for _, m := range all {
		if e.m.MaxHeight > 0 && float64(m.H) > maxH {
			continue
		}
		if e.m.MinFill > 0 && float64(m.Pixels) < e.m.MinFill*float64(m.W*m.H) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// largest is the index of the mark of the most pixels, the nearest column x
// among equals, -1 for none: the selected target's whole plate outweighs a
// hurt enemy's short bar beside it.
func largest(marks []mark, x float64) int {
	best := -1
	for i, m := range marks {
		switch {
		case best < 0, m.Pixels > marks[best].Pixels:
			best = i
		case m.Pixels == marks[best].Pixels && math.Abs(m.X-x) < math.Abs(marks[best].X-x):
			best = i
		}
	}
	return best
}

// scale maps a box in the client's pixels to a frame of size w x h.
func (e *markerEye) scale(b [4]int, w, h int) image.Rectangle {
	fx, fy := float64(w)/float64(e.client[0]), float64(h)/float64(e.client[1])
	r := image.Rect(int(float64(b[0])*fx), int(float64(b[1])*fy), int(float64(b[0]+b[2])*fx), int(float64(b[1]+b[3])*fy))
	return r.Intersect(image.Rect(0, 0, w, h))
}

func asRGBA(img image.Image) *image.RGBA {
	if r, ok := img.(*image.RGBA); ok {
		return r
	}
	b := img.Bounds()
	r := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(r, r.Bounds(), img, b.Min, draw.Src)
	return r
}

// mark is one patch of the marker's colour: its centre in frame pixels,
// and its bounding box's width and height.
type mark struct {
	X, Y   float64
	Pixels int
	W, H   int
}

// A bar is a few rows of the colour; the numbers or a buff icon over it
// break it into pieces a few pixels apart, which are still one bar.
const (
	gapX = 3 // pixels between two pieces of one row
	gapY = 2 // rows between two pieces
)

// run is a stretch of one row holding the colour, short gaps included:
// columns x0 to x1 (exclusive), n pixels of the colour.
type run struct {
	y, x0, x1, n int
}

func has(c fight.Color, r, g, b uint8) bool {
	return r >= c.Lo[0] && r <= c.Hi[0] && g >= c.Lo[1] && g <= c.Hi[1] && b >= c.Lo[2] && b <= c.Hi[2]
}

// appendRuns adds r's runs of colour c, leaving out ignored pixels.
func appendRuns(out []run, img *image.RGBA, r image.Rectangle, c fight.Color, ignored func(x, y int) bool) []run {
	o := img.Bounds().Min
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := img.PixOffset(o.X+r.Min.X, o.Y+y)
		cur := run{y: y, x0: -1}
		for x := r.Min.X; x < r.Max.X; x++ {
			if has(c, img.Pix[i], img.Pix[i+1], img.Pix[i+2]) && !ignored(x, y) {
				if cur.x0 >= 0 && x-cur.x1 > gapX {
					out = append(out, cur)
					cur = run{y: y, x0: -1}
				}
				if cur.x0 < 0 {
					cur.x0 = x
				}
				cur.x1, cur.n = x+1, cur.n+1
			}
			i += 4
		}
		if cur.x0 >= 0 {
			out = append(out, cur)
		}
	}
	return out
}

// blobs joins runs that touch, within the gaps, into marks of at least min
// pixels: one per bar, so two enemies' bars are two marks, not one aim
// between them. Cheap: a frame holds a few dozen runs.
func blobs(runs []run, least int) []mark {
	sort.Slice(runs, func(i, j int) bool {
		if runs[i].y != runs[j].y {
			return runs[i].y < runs[j].y
		}
		return runs[i].x0 < runs[j].x0
	})
	parent := make([]int, len(runs))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	lo := 0 // the first run within gapY rows above
	for i, r := range runs {
		for runs[lo].y < r.y-gapY {
			lo++
		}
		for j := lo; j < i; j++ {
			q := runs[j]
			if q.y < r.y && q.x0 <= r.x1+gapX && r.x0 <= q.x1+gapX {
				parent[find(j)] = find(i)
			}
		}
	}
	type acc struct {
		sx, sy, n      float64
		x0, x1, y0, y1 int
	}
	sums := map[int]*acc{}
	var roots []int
	for i, r := range runs {
		k := find(i)
		a := sums[k]
		if a == nil {
			a = &acc{x0: r.x0, x1: r.x1, y0: r.y, y1: r.y}
			sums[k] = a
			roots = append(roots, k)
		}
		n := float64(r.n)
		a.sx += n * float64(r.x0+r.x1-1) / 2
		a.sy += n * float64(r.y)
		a.n += n
		a.x0, a.x1 = min(a.x0, r.x0), max(a.x1, r.x1)
		a.y0, a.y1 = min(a.y0, r.y), max(a.y1, r.y)
	}
	var out []mark
	for _, k := range roots {
		if a := sums[k]; int(a.n) >= least {
			out = append(out, mark{X: a.sx / a.n, Y: a.sy / a.n, Pixels: int(a.n), W: a.x1 - a.x0, H: a.y1 - a.y0 + 1})
		}
	}
	return out
}
