package combat

import (
	"image"
	"image/draw"
)

// Features are what one frame shows a fighter.
type Features struct {
	// Target says an enemy is selected (its name's colour); NamePixels
	// counts them.
	Target     bool `json:"target"`
	NamePixels int  `json:"name_pixels"`
	// Marker says an overhead bar is on screen; Marks are each bar (a
	// patch of the marker's colour, at least MarkerMin pixels) and MarkerX,
	// MarkerY the centre of the one the camera faces, in frame pixels: the
	// one nearest the screen's centre here, the one the fighter tracks once
	// it chose (Fighter.OnFrame). MarkerPixels counts every pixel of the
	// colour.
	Marker           bool    `json:"marker"`
	MarkerX, MarkerY float64 `json:"-"`
	MarkerPixels     int     `json:"marker_pixels"`
	Marks            []Mark  `json:"marks,omitempty"`
	// HP is the share of the health bar filled.
	HP float64 `json:"hp"`
	// Danger says a danger zone holds its colour; DangerPixels counts them
	// per zone.
	Danger       bool  `json:"danger,omitempty"`
	DangerPixels []int `json:"danger_pixels,omitempty"`
	// Bright is each skill slot's mean brightness (0 for a skill without a
	// slot), Ready whether it reads ready.
	Bright []float64 `json:"bright"`
	Ready  []bool    `json:"ready"`
	// Width and Height are the frame's.
	Width, Height int `json:"-"`
}

// Measure reads a frame.
func (s Spec) Measure(img image.Image) Features {
	rgba := asRGBA(img)
	b := rgba.Bounds()
	w, h := b.Dx(), b.Dy()
	f := Features{Width: w, Height: h}
	f.NamePixels = count(rgba, s.scale(s.Name, w, h), s.NameColor)
	f.Target = f.NamePixels >= s.NameMin
	ignore := make([]image.Rectangle, len(s.Ignore))
	for i, b := range s.Ignore {
		ignore[i] = s.scale(b, w, h)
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
	for _, m := range s.Marker {
		runs = appendRuns(runs, rgba, s.scale(m, w, h), s.MarkerColor, ignored)
	}
	for _, r := range runs {
		f.MarkerPixels += r.n
	}
	f.Marks = blobs(runs, s.MarkerMin)
	if i := nearestX(f.Marks, float64(w)/2); i >= 0 {
		f.Marker, f.MarkerX, f.MarkerY = true, f.Marks[i].X, f.Marks[i].Y
	}
	f.HP = fill(rgba, s.scale(s.HP, w, h), s.HPColor)
	for _, z := range s.Danger {
		n := count(rgba, s.scale(z.Box, w, h), z.Color)
		f.DangerPixels = append(f.DangerPixels, n)
		f.Danger = f.Danger || n >= z.Min
	}
	f.Bright = make([]float64, len(s.Skills))
	f.Ready = make([]bool, len(s.Skills))
	for i, k := range s.Skills {
		if k.Slot == nil {
			f.Ready[i] = true
			continue
		}
		f.Bright[i] = brightness(rgba, s.scale(*k.Slot, w, h))
		f.Ready[i] = f.Bright[i] >= k.ReadyMin
	}
	return f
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

// each visits the pixels of r (frame coordinates from the frame's origin).
func each(img *image.RGBA, r image.Rectangle, fn func(x, y int, cr, cg, cb uint8)) {
	o := img.Bounds().Min
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i := img.PixOffset(o.X+r.Min.X, o.Y+y)
		for x := r.Min.X; x < r.Max.X; x++ {
			fn(x, y, img.Pix[i], img.Pix[i+1], img.Pix[i+2])
			i += 4
		}
	}
}

func count(img *image.RGBA, r image.Rectangle, c Color) int {
	n := 0
	each(img, r, func(_, _ int, cr, cg, cb uint8) {
		if c.has(cr, cg, cb) {
			n++
		}
	})
	return n
}

// fill is the share of r's width from its first to its last column holding
// the colour: a bar fills from one end, and the numbers printed over it
// (774/919) cover some of its columns.
func fill(img *image.RGBA, r image.Rectangle, c Color) float64 {
	if r.Dx() <= 0 {
		return 0
	}
	lo, hi := r.Max.X, r.Min.X-1
	each(img, r, func(x, _ int, cr, cg, cb uint8) {
		if c.has(cr, cg, cb) {
			lo, hi = min(lo, x), max(hi, x)
		}
	})
	if hi < lo {
		return 0
	}
	return float64(hi-lo+1) / float64(r.Dx())
}

// brightness is r's mean of max(R, G, B).
func brightness(img *image.RGBA, r image.Rectangle) float64 {
	var sum float64
	n := 0
	each(img, r, func(_, _ int, cr, cg, cb uint8) {
		sum += float64(max(cr, cg, cb))
		n++
	})
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}
