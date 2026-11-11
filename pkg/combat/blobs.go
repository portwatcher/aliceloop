package combat

import (
	"image"
	"math"
	"sort"
)

// Mark is one overhead bar on a frame: a patch of the marker's colour.
type Mark struct {
	X      float64 `json:"x"` // its centre, frame pixels
	Y      float64 `json:"y"`
	Pixels int     `json:"pixels"`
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

// appendRuns adds r's runs of colour c, leaving out ignored pixels.
func appendRuns(out []run, img *image.RGBA, r image.Rectangle, c Color, ignored func(x, y int) bool) []run {
	o := img.Bounds().Min
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := img.PixOffset(o.X+r.Min.X, o.Y+y)
		cur := run{y: y, x0: -1}
		for x := r.Min.X; x < r.Max.X; x++ {
			if c.has(img.Pix[i], img.Pix[i+1], img.Pix[i+2]) && !ignored(x, y) {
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
func blobs(runs []run, min int) []Mark {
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
	var find func(int) int
	find = func(i int) int {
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
	type acc struct{ sx, sy, n float64 }
	sums := map[int]*acc{}
	var roots []int
	for i, r := range runs {
		k := find(i)
		a := sums[k]
		if a == nil {
			a = &acc{}
			sums[k] = a
			roots = append(roots, k)
		}
		n := float64(r.n)
		a.sx += n * float64(r.x0+r.x1-1) / 2
		a.sy += n * float64(r.y)
		a.n += n
	}
	var out []Mark
	for _, k := range roots {
		if a := sums[k]; int(a.n) >= min {
			out = append(out, Mark{X: a.sx / a.n, Y: a.sy / a.n, Pixels: int(a.n)})
		}
	}
	return out
}

// nearestX is the index of the mark nearest column x, -1 for none.
func nearestX(marks []Mark, x float64) int {
	best, bd := -1, math.Inf(1)
	for i, m := range marks {
		if d := math.Abs(m.X - x); d < bd {
			best, bd = i, d
		}
	}
	return best
}
