package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
)

// ClosedSquares detects axis-aligned, approximately square framed controls
// across the entire image. Opposing vertical edges propose a box; both
// horizontal borders and both vertical borders must independently support it.
// Rounded corners are permitted. Geometric boundaries do not prove that an
// object is clickable; callers must associate the boxes with visible text and
// reject ambiguity. No page-specific colors, templates or regions are used.
func ClosedSquares(ctx context.Context, img image.Image) ([]image.Rectangle, error) {
	if img == nil || img.Bounds().Empty() {
		return nil, fmt.Errorf("control detection needs a nonempty image")
	}
	b := img.Bounds()
	scale := math.Min(1, 1280/float64(max(b.Dx(), b.Dy())))
	w, h := int(math.Round(float64(b.Dx())*scale)), int(math.Round(float64(b.Dy())*scale))
	if w < 8 || h < 8 {
		return nil, nil
	}
	rgb := make([][3]int16, w*h)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			r, g, bb, _ := img.At(b.Min.X+min(b.Dx()-1, int(float64(x)/scale)), b.Min.Y+min(b.Dy()-1, int(float64(y)/scale))).RGBA()
			rgb[y*w+x] = [3]int16{int16(r >> 8), int16(g >> 8), int16(bb >> 8)}
		}
	}
	vertical, horizontal := make([]bool, w*h), make([]bool, w*h)
	contrast := func(a, b [3]int16) bool {
		for k := 0; k < 3; k++ {
			d := a[k] - b[k]
			if d > 32 || d < -32 {
				return true
			}
		}
		return false
	}
	for y := 1; y < h; y++ {
		for x := 1; x < w; x++ {
			k := y*w + x
			vertical[k] = contrast(rgb[k], rgb[k-1])
			horizontal[k] = contrast(rgb[k], rgb[k-w])
		}
	}
	type segment struct{ x, from, to int }
	var sides []segment
	minSide := max(8, min(w, h)/80)
	maxSide := min(w, h) / 3
	for x := 1; x < w; x++ {
		start, last := -1, -1
		flush := func() {
			if start >= 0 && last-start+1 >= minSide && last-start+1 <= maxSide {
				sides = append(sides, segment{x, start, last})
			}
			start, last = -1, -1
		}
		for y := 1; y < h; y++ {
			if vertical[y*w+x] {
				if start < 0 {
					start = y
				}
				last = y
			} else if start >= 0 && y-last > 1 {
				flush()
			}
		}
		flush()
	}
	if len(sides) > 20000 {
		return nil, fmt.Errorf("too many control borders to resolve safely")
	}
	// Edge coverage excludes rounded corners, not missing straight borders.
	coverage := func(edges []bool, line, from, to int, isHorizontal bool) float64 {
		if to <= from {
			return 0
		}
		hit := 0
		for p := from; p < to; p++ {
			found := false
			for delta := -1; delta <= 1; delta++ {
				x, y := line+delta, p
				if isHorizontal {
					x, y = p, line+delta
				}
				if x >= 0 && x < w && y >= 0 && y < h && edges[y*w+x] {
					found = true
					break
				}
			}
			if found {
				hit++
			}
		}
		return float64(hit) / float64(to-from)
	}
	bestRow := func(from, to, x1, x2 int) (int, float64) {
		best, score := -1, 0.0
		for y := max(1, from); y <= min(h-2, to); y++ {
			v := coverage(horizontal, y, x1, x2, true)
			if v > score {
				best, score = y, v
			}
		}
		return best, score
	}
	type detected struct {
		box   image.Rectangle
		score float64
	}
	var all []detected
	for i, left := range sides {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lh := left.to - left.from + 1
		for _, right := range sides[i+1:] {
			width := right.x - left.x
			if width > lh*3/2 {
				break
			}
			if width < minSide || width < lh*3/4 {
				continue
			}
			rh := right.to - right.from + 1
			if width < rh*3/4 || width > rh*3/2 {
				continue
			}
			if min(left.to, right.to)-max(left.from, right.from) < min(lh, rh)*3/4 {
				continue
			}
			trim := max(2, width/6)
			margin := max(2, width/5)
			top, ts := bestRow(min(left.from, right.from)-margin, max(left.from, right.from)+margin/2, left.x+trim, right.x-trim)
			bottom, bs := bestRow(min(left.to, right.to)-margin/2, max(left.to, right.to)+margin, left.x+trim, right.x-trim)
			if ts < .85 || bs < .85 || top < 0 || bottom <= top {
				continue
			}
			height := bottom - top
			if float64(width)/float64(height) < .82 || float64(width)/float64(height) > 1.22 {
				continue
			}
			vtrim := max(2, height/6)
			ls := coverage(vertical, left.x, top+vtrim, bottom-vtrim, false)
			rs := coverage(vertical, right.x, top+vtrim, bottom-vtrim, false)
			if ls < .85 || rs < .85 {
				continue
			}
			all = append(all, detected{image.Rect(left.x, top, right.x+1, bottom+1), (ts + bs + ls + rs) / 4})
			if len(all) > 10000 {
				return nil, fmt.Errorf("too many closed controls to resolve safely")
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].score != all[j].score {
			return all[i].score > all[j].score
		}
		a, b := all[i].box, all[j].box
		return a.Dx()*a.Dy() > b.Dx()*b.Dy()
	})
	var kept []image.Rectangle
	for _, candidate := range all {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		duplicate := false
		for _, box := range kept {
			intersection := candidate.box.Intersect(box)
			overlap := intersection.Dx() * intersection.Dy()
			union := box.Dx()*box.Dy() + candidate.box.Dx()*candidate.box.Dy() - overlap
			if float64(overlap) > .65*float64(union) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			kept = append(kept, candidate.box)
		}
	}
	for i, box := range kept {
		kept[i] = image.Rect(b.Min.X+int(math.Round(float64(box.Min.X)/scale)), b.Min.Y+int(math.Round(float64(box.Min.Y)/scale)), b.Min.X+int(math.Round(float64(box.Max.X)/scale)), b.Min.Y+int(math.Round(float64(box.Max.Y)/scale))).Intersect(b)
	}
	return kept, nil
}
