package ocr

import (
	"fmt"
	"image"
	"math"
)

// rgbPlane holds 16-bit RGB samples, and for templates a mask of the pixels
// that take part in matching.
type rgbPlane struct {
	w, h int
	px   []int32
	mask []bool
}

func toPlane(img image.Image, r image.Rectangle) rgbPlane {
	p := rgbPlane{w: r.Dx(), h: r.Dy(), px: make([]int32, 3*r.Dx()*r.Dy())}
	i := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			p.px[i], p.px[i+1], p.px[i+2] = int32(cr), int32(cg), int32(cb)
			i += 3
		}
	}
	return p
}

// MatchTemplate returns the best normalized RGB similarity within a region:
// one minus the mean absolute channel difference, sampled every second
// pixel for large templates. A position stops accumulating once it cannot
// beat the best so far, which keeps full-frame searches such as a map
// marker affordable without changing the result.
func MatchTemplate(img, template image.Image, region image.Rectangle) (float64, image.Rectangle, error) {
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if tb.Empty() || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return 0, image.Rectangle{}, fmt.Errorf("template does not fit ROI")
	}
	score, at := matchPlanes(toPlane(img, region), toPlane(template, tb))
	min := region.Min.Add(at)
	return score, image.Rectangle{Min: min, Max: min.Add(tb.Size())}, nil
}

func matchPlanes(src, tmpl rgbPlane) (float64, image.Point) {
	sample := 1
	if tmpl.w*tmpl.h > 4096 {
		sample = 2
	}
	// Offsets of the sampled template pixels and the total channel range.
	var offsets []int
	var tpx []int32
	for j := 0; j < tmpl.h; j += sample {
		for i := 0; i < tmpl.w; i += sample {
			k := j*tmpl.w + i
			if tmpl.mask != nil && !tmpl.mask[k] {
				continue
			}
			offsets = append(offsets, 3*(j*src.w+i))
			tpx = append(tpx, tmpl.px[3*k], tmpl.px[3*k+1], tmpl.px[3*k+2])
		}
	}
	if len(offsets) == 0 {
		return 0, image.Point{}
	}
	n := int64(len(offsets)) * 3 * 65535
	bestSum := int64(math.MaxInt64)
	var best image.Point
	for y := 0; y <= src.h-tmpl.h; y++ {
		for x := 0; x <= src.w-tmpl.w; x++ {
			base := 3 * (y*src.w + x)
			var sum int64
			for k, off := range offsets {
				o := base + off
				sum += abs32(src.px[o]-tpx[3*k]) + abs32(src.px[o+1]-tpx[3*k+1]) + abs32(src.px[o+2]-tpx[3*k+2])
				if sum >= bestSum {
					break
				}
			}
			if sum < bestSum {
				bestSum = sum
				best = image.Pt(x, y)
			}
		}
	}
	return 1 - float64(bestSum)/float64(n), best
}

func abs32(v int32) int64 {
	if v < 0 {
		return int64(-v)
	}
	return int64(v)
}

// rotatedPlane rotates a template clockwise by deg about its center, keeping
// its size; pixels that fall outside the source, or are transparent, are
// masked out of matching.
func rotatedPlane(template image.Image, deg float64) rgbPlane {
	tb := template.Bounds()
	src := toPlane(template, tb)
	w, h := tb.Dx(), tb.Dy()
	out := rgbPlane{w: w, h: h, px: make([]int32, 3*w*h), mask: make([]bool, w*h)}
	cx, cy := float64(w-1)/2, float64(h-1)/2
	sin, cos := math.Sincos(deg * math.Pi / 180)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			sx := int(math.Round(cx + dx*cos + dy*sin))
			sy := int(math.Round(cy - dx*sin + dy*cos))
			if sx < 0 || sy < 0 || sx >= w || sy >= h {
				continue
			}
			if _, _, _, a := template.At(tb.Min.X+sx, tb.Min.Y+sy).RGBA(); a < 0x8000 {
				continue
			}
			k, s := y*w+x, 3*(sy*w+sx)
			out.mask[k] = true
			copy(out.px[3*k:3*k+3], src.px[s:s+3])
		}
	}
	return out
}

// MatchTemplateRotated matches a template drawn pointing up at n evenly
// spaced orientations and returns the best score, box, and the clockwise
// angle in degrees from up (screen north) that matched.
func MatchTemplateRotated(img, template image.Image, region image.Rectangle, n int) (float64, image.Rectangle, float64, error) {
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if n < 1 || tb.Empty() || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return 0, image.Rectangle{}, 0, fmt.Errorf("template does not fit ROI")
	}
	src := toPlane(img, region)
	best, angle := -1.0, 0.0
	var at image.Point
	for k := 0; k < n; k++ {
		deg := float64(k) * 360 / float64(n)
		score, p := matchPlanes(src, rotatedPlane(template, deg))
		if score > best {
			best, at, angle = score, p, deg
		}
	}
	min := region.Min.Add(at)
	return best, image.Rectangle{Min: min, Max: min.Add(tb.Size())}, angle, nil
}

// ColorDirection finds pixels of a color between inner and outer pixels from
// center and returns the direction of their mean offset in screen degrees
// (0 = right, 90 = down), with the number of matching pixels. Games draw a
// view cone in front of a map marker; its pixels point where the camera
// faces.
func ColorDirection(img image.Image, center image.Point, inner, outer int, spec string, tolerance float64) (float64, int, error) {
	tr, tg, tb, defTol, err := parseColor(spec)
	if err != nil {
		return 0, 0, err
	}
	if tolerance <= 0 {
		tolerance = defTol
	}
	box := image.Rect(center.X-outer, center.Y-outer, center.X+outer+1, center.Y+outer+1).Intersect(img.Bounds())
	var sx, sy float64
	matched := 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			dx, dy := x-center.X, y-center.Y
			if d2 := dx*dx + dy*dy; d2 < inner*inner || d2 > outer*outer {
				continue
			}
			r, g, b, _ := img.At(x, y).RGBA()
			if (abs(int(r)-tr)+abs(int(g)-tg)+abs(int(b)-tb))/(3*65535) > tolerance {
				continue
			}
			sx += float64(dx)
			sy += float64(dy)
			matched++
		}
	}
	if matched == 0 || math.Hypot(sx, sy) < 1e-9 {
		return 0, matched, nil
	}
	return math.Atan2(sy, sx) * 180 / math.Pi, matched, nil
}
