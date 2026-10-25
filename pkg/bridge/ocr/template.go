package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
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
// one minus the mean absolute channel difference. Large opaque templates
// sample every second pixel and use coarse-to-fine search. Masked templates
// evaluate all visible pixels, using conservative bounds to speed up the
// exhaustive search without discarding a possible match.
func MatchTemplate(img, template image.Image, region image.Rectangle) (float64, image.Rectangle, error) {
	return MatchTemplateContext(context.Background(), img, template, region)
}

// MatchTemplateContext is MatchTemplate with cancellation between rows.
func MatchTemplateContext(ctx context.Context, img, template image.Image, region image.Rectangle) (float64, image.Rectangle, error) {
	return matchTemplateContext(ctx, img, template, region, -1)
}

// MatchTemplateAboveContext finds the best match at or above minimum, or
// returns a zero score and empty box. The bound avoids expensive ranking of
// irrelevant low-scoring candidates on frames where the target is absent.
func MatchTemplateAboveContext(ctx context.Context, img, template image.Image, region image.Rectangle, minimum float64) (float64, image.Rectangle, error) {
	if math.IsNaN(minimum) || minimum < 0 || minimum > 1 {
		return 0, image.Rectangle{}, fmt.Errorf("template minimum must be between 0 and 1")
	}
	return matchTemplateContext(ctx, img, template, region, minimum)
}

func matchTemplateContext(ctx context.Context, img, template image.Image, region image.Rectangle, minimum float64) (float64, image.Rectangle, error) {
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if tb.Empty() || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return 0, image.Rectangle{}, fmt.Errorf("template does not fit ROI")
	}
	tmpl := rotatedPlane(template, 0)
	if !hasOpaqueSamples(tmpl) {
		return 0, image.Rectangle{}, fmt.Errorf("template has no opaque pixels")
	}
	score, at, _, err := searchAbove(ctx, toPlane(img, region), []rgbPlane{tmpl}, minimum)
	if err != nil {
		return 0, image.Rectangle{}, err
	}
	if score < minimum {
		return 0, image.Rectangle{}, nil
	}
	min := region.Min.Add(at)
	return score, image.Rectangle{Min: min, Max: min.Add(tb.Size())}, nil
}

// MatchTemplateRotated matches a template drawn pointing up at n evenly
// spaced orientations and returns the best score, box, and the clockwise
// angle in degrees from up (screen north) that matched.
func MatchTemplateRotated(img, template image.Image, region image.Rectangle, n int) (float64, image.Rectangle, float64, error) {
	return MatchTemplateRotatedContext(context.Background(), img, template, region, n)
}

// MatchTemplateRotatedContext is MatchTemplateRotated with cancellation.
func MatchTemplateRotatedContext(ctx context.Context, img, template image.Image, region image.Rectangle, n int) (float64, image.Rectangle, float64, error) {
	return matchTemplateRotatedContext(ctx, img, template, region, n, -1)
}

// MatchTemplateRotatedAboveContext is the rotated form of
// MatchTemplateAboveContext, with the same inclusive minimum score.
func MatchTemplateRotatedAboveContext(ctx context.Context, img, template image.Image, region image.Rectangle, n int, minimum float64) (float64, image.Rectangle, float64, error) {
	if math.IsNaN(minimum) || minimum < 0 || minimum > 1 {
		return 0, image.Rectangle{}, 0, fmt.Errorf("template minimum must be between 0 and 1")
	}
	return matchTemplateRotatedContext(ctx, img, template, region, n, minimum)
}

func matchTemplateRotatedContext(ctx context.Context, img, template image.Image, region image.Rectangle, n int, minimum float64) (float64, image.Rectangle, float64, error) {
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if n < 1 || tb.Empty() || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return 0, image.Rectangle{}, 0, fmt.Errorf("template does not fit ROI")
	}
	tmpls := make([]rgbPlane, n)
	for k := range tmpls {
		tmpls[k] = rotatedPlane(template, float64(k)*360/float64(n))
	}
	if !hasOpaqueSamples(tmpls[0]) {
		return 0, image.Rectangle{}, 0, fmt.Errorf("template has no opaque pixels")
	}
	score, at, k, err := searchAbove(ctx, toPlane(img, region), tmpls, minimum)
	if err != nil {
		return 0, image.Rectangle{}, 0, err
	}
	if score < minimum {
		return 0, image.Rectangle{}, 0, nil
	}
	min := region.Min.Add(at)
	return score, image.Rectangle{Min: min, Max: min.Add(tb.Size())}, float64(k) * 360 / float64(n), nil
}

func hasOpaqueSamples(p rgbPlane) bool {
	if p.mask == nil {
		return p.w > 0 && p.h > 0
	}
	for _, opaque := range p.mask {
		if opaque {
			return true
		}
	}
	return false
}

// exhaustiveBudget is the number of pixel comparisons a search runs in full.
// Above it, a coarse pass on shrunken planes ranks candidate positions and
// orientations, and only the strongest few are rescored at full resolution
// in a small window. A 1920×1080 frame against a 40-pixel marker at 36
// orientations drops from minutes to well under a second this way.
const exhaustiveBudget = 3e8

// search finds the best of several same-sized templates (one per
// orientation) in src and returns its score, position, and index.
func search(ctx context.Context, src rgbPlane, tmpls []rgbPlane) (float64, image.Point, int, error) {
	return searchAbove(ctx, src, tmpls, -1)
}

func searchAbove(ctx context.Context, src rgbPlane, tmpls []rgbPlane, minimum float64) (float64, image.Point, int, error) {
	if len(tmpls) == 0 {
		return 0, image.Point{}, 0, fmt.Errorf("no template")
	}
	if transparentPlane(tmpls[0]) {
		// Coarse averaging is not a safe rejection test for alpha masks:
		// scene blocks include background pixels absent from the template.
		// It supplies only a starting score for the exact masked scan.
		s, p, k, err := coarseSearch(ctx, src, tmpls)
		if err != nil {
			return 0, image.Point{}, 0, err
		}
		if s < minimum {
			s, p, k = math.Nextafter(minimum, math.Inf(-1)), image.Point{}, 0
		}
		return maskedSearch(ctx, src, tmpls, s, p, k)
	}
	return coarseSearch(ctx, src, tmpls)
}

func coarseSearch(ctx context.Context, src rgbPlane, tmpls []rgbPlane) (float64, image.Point, int, error) {
	tw, th := tmpls[0].w, tmpls[0].h
	side := tw
	if th < side {
		side = th
	}
	f := 1
	if side >= 16 {
		f = side / 8
		if f > 4 {
			f = 4
		}
	}
	cost := float64(src.w*src.h) * float64(tw*th) * float64(len(tmpls))
	if f < 2 || cost <= exhaustiveBudget {
		return exhaustive(ctx, src, tmpls)
	}
	coarse := shrink(src, f)
	type candidate struct {
		score float64
		at    image.Point
		k     int
	}
	var cands []candidate
	for k, t := range tmpls {
		ct := shrink(t, f)
		if ct.w < 2 || ct.h < 2 || ct.w > coarse.w || ct.h > coarse.h {
			return exhaustive(ctx, src, tmpls)
		}
		s, p := matchPlanes(ctx, coarse, ct)
		if err := ctx.Err(); err != nil {
			return 0, image.Point{}, 0, err
		}
		cands = append(cands, candidate{s, p, k})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	if len(cands) > 4 {
		cands = cands[:4]
	}
	neighbors := []int{0}
	if len(tmpls) > 1 {
		neighbors = []int{-1, 0, 1}
	}
	best, bestK := -1.0, 0
	var bestAt image.Point
	for _, c := range cands {
		win := image.Rect(c.at.X*f-f-1, c.at.Y*f-f-1, c.at.X*f+tw+f+1, c.at.Y*f+th+f+1).Intersect(image.Rect(0, 0, src.w, src.h))
		if win.Dx() < tw || win.Dy() < th {
			continue
		}
		window := crop(src, win)
		for _, dk := range neighbors {
			k := (c.k + dk + len(tmpls)) % len(tmpls)
			s, p := matchPlanes(ctx, window, tmpls[k])
			if err := ctx.Err(); err != nil {
				return 0, image.Point{}, 0, err
			}
			if s > best {
				best, bestAt, bestK = s, p.Add(win.Min), k
			}
		}
	}
	if best < 0 {
		return exhaustive(ctx, src, tmpls)
	}
	return best, bestAt, bestK, nil
}

func exhaustive(ctx context.Context, src rgbPlane, tmpls []rgbPlane) (float64, image.Point, int, error) {
	best, bestK := -1.0, 0
	var at image.Point
	for k, t := range tmpls {
		s, p := matchPlanes(ctx, src, t)
		if err := ctx.Err(); err != nil {
			return 0, image.Point{}, 0, err
		}
		if s > best {
			best, at, bestK = s, p, k
		}
	}
	return best, at, bestK, nil
}

// matchPlanes scans every position of tmpl inside src. A position stops
// accumulating once it cannot beat the best so far, and cancellation is
// checked once per row.
func matchPlanes(ctx context.Context, src, tmpl rgbPlane) (float64, image.Point) {
	sample := 1
	if tmpl.w*tmpl.h > 4096 && !transparentPlane(tmpl) {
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
	done := ctx.Done()
	for y := 0; y <= src.h-tmpl.h; y++ {
		select {
		case <-done:
			return 0, best
		default:
		}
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

// shrink averages f×f blocks. A masked template keeps a block when at least
// half of its pixels take part in matching.
func shrink(p rgbPlane, f int) rgbPlane {
	w, h := p.w/f, p.h/f
	out := rgbPlane{w: w, h: h, px: make([]int32, 3*w*h)}
	if p.mask != nil {
		out.mask = make([]bool, w*h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b int64
			count, used := 0, 0
			for j := 0; j < f; j++ {
				for i := 0; i < f; i++ {
					k := (y*f+j)*p.w + x*f + i
					if p.mask != nil && !p.mask[k] {
						continue
					}
					r += int64(p.px[3*k])
					g += int64(p.px[3*k+1])
					b += int64(p.px[3*k+2])
					used++
				}
			}
			count = f * f
			o := y*w + x
			if used == 0 {
				continue
			}
			out.px[3*o], out.px[3*o+1], out.px[3*o+2] = int32(r/int64(used)), int32(g/int64(used)), int32(b/int64(used))
			if out.mask != nil {
				out.mask[o] = used*2 >= count
			}
		}
	}
	return out
}

// crop copies a window of a plane so matchPlanes can scan it alone.
func crop(p rgbPlane, r image.Rectangle) rgbPlane {
	out := rgbPlane{w: r.Dx(), h: r.Dy(), px: make([]int32, 3*r.Dx()*r.Dy())}
	for y := 0; y < out.h; y++ {
		src := 3 * ((r.Min.Y+y)*p.w + r.Min.X)
		copy(out.px[3*y*out.w:3*(y+1)*out.w], p.px[src:src+3*out.w])
	}
	return out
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
