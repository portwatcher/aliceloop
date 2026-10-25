package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
)

// ClosedCircles detects closed circular borders over the entire captured frame.
// Gradient-normal votes propose centers; every quadrant must support a radial
// edge. Detection is bounded and cancellable; overflow is an error rather than
// a partial candidate list. A circle alone does not prove clickability.
func ClosedCircles(ctx context.Context, img image.Image) ([]image.Rectangle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, fmt.Errorf("circle detection needs a nonempty image")
	}
	circles, err := circleCandidates(ctx, img)
	if err != nil {
		return nil, err
	}
	boxes := make([]image.Rectangle, 0, len(circles))
	for _, c := range circles {
		boxes = append(boxes, image.Rect(int(math.Round(c.X-c.R)), int(math.Round(c.Y-c.R)), int(math.Round(c.X+c.R))+1, int(math.Round(c.Y+c.R))+1).Intersect(img.Bounds()))
	}
	return boxes, nil
}

type circleControl struct {
	X, Y, R float64
	Score   float64
	Votes   int
}

// Gradient-normal center votes are followed by full perimeter and per-quadrant
// support. No application colors, templates or regions are used.
func circleCandidates(ctx context.Context, img image.Image) ([]circleControl, error) {
	b := img.Bounds()
	scale := math.Min(1, 960/float64(max(b.Dx(), b.Dy())))
	w, h := int(float64(b.Dx())*scale), int(float64(b.Dy())*scale)
	if w < 12 || h < 12 {
		return nil, nil
	}
	gray := make([]float64, w*h)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			r, g, bb, _ := img.At(b.Min.X+int(float64(x)/scale), b.Min.Y+int(float64(y)/scale)).RGBA()
			gray[y*w+x] = (.299*float64(r) + .587*float64(g) + .114*float64(bb)) / 257
		}
	}
	blur := make([]float64, w*h)
	for y := 1; y < h-1; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 1; x < w-1; x++ {
			k := y*w + x
			blur[k] = (gray[k-w-1] + gray[k-w] + gray[k-w+1] + gray[k-1] + gray[k] + gray[k+1] + gray[k+w-1] + gray[k+w] + gray[k+w+1]) / 9
		}
	}
	gx, gy, mag := make([]float64, w*h), make([]float64, w*h), make([]float64, w*h)
	aw, ah := (w+1)/2, (h+1)/2
	acc := make([]int, aw*ah)
	minR, maxR := max(5, min(w, h)/100), min(w, h)/6
	for y := 2; y < h-2; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 2; x < w-2; x++ {
			k := y*w + x
			gx[k] = blur[k-w+1] + 2*blur[k+1] + blur[k+w+1] - blur[k-w-1] - 2*blur[k-1] - blur[k+w-1]
			gy[k] = blur[k+w-1] + 2*blur[k+w] + blur[k+w+1] - blur[k-w-1] - 2*blur[k-w] - blur[k-w+1]
			mag[k] = math.Hypot(gx[k], gy[k])
			if mag[k] < 32 {
				continue
			}
			nx, ny := gx[k]/mag[k], gy[k]/mag[k]
			for r := minR; r <= maxR; r++ {
				for _, sign := range []float64{-1, 1} {
					xx, yy := int(math.Round((float64(x)+sign*nx*float64(r))/2)), int(math.Round((float64(y)+sign*ny*float64(r))/2))
					if xx > 0 && yy > 0 && xx < aw-1 && yy < ah-1 {
						acc[yy*aw+xx]++
					}
				}
			}
		}
	}
	type center struct{ x, y, v int }
	var candidates []center
	for y := 1; y < ah-1; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 1; x < aw-1; x++ {
			v := acc[y*aw+x]
			if v < 25 {
				continue
			}
			peak := true
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if acc[(y+dy)*aw+x+dx] > v {
						peak = false
					}
				}
			}
			if peak {
				candidates = append(candidates, center{x * 2, y * 2, v})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].v > candidates[j].v })
	if len(candidates) > 10000 {
		return nil, fmt.Errorf("too many circle centers to resolve safely")
	}
	var found []circleControl
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		best := circleControl{}
		for r := minR; r <= maxR; r++ {
			hits := [4]int{}
			for a := 0; a < 72; a++ {
				theta := float64(a) * 2 * math.Pi / 72
				nx, ny := math.Cos(theta), math.Sin(theta)
				xx, yy := int(math.Round(float64(c.x)+float64(r)*nx)), int(math.Round(float64(c.y)+float64(r)*ny))
				hit := false
				for dy := -1; dy <= 1 && !hit; dy++ {
					for dx := -1; dx <= 1; dx++ {
						x, y := xx+dx, yy+dy
						if x < 2 || y < 2 || x >= w-2 || y >= h-2 {
							continue
						}
						k := y*w + x
						if mag[k] >= 32 && math.Abs(gx[k]*nx+gy[k]*ny) >= mag[k]*.9 {
							hit = true
							break
						}
					}
				}
				if hit {
					hits[a/18]++
				}
				if a%18 == 17 && hits[a/18] < 14 {
					break
				}
			}
			count := hits[0] + hits[1] + hits[2] + hits[3]
			score := float64(count) / 72
			if score >= .88 && min(hits[0], hits[1], hits[2], hits[3]) >= 14 && (score > best.Score || score == best.Score && float64(r) > best.R) {
				best = circleControl{float64(c.x), float64(c.y), float64(r), score, c.v}
			}
		}
		if best.R > 0 {
			found = append(found, best)
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Score != found[j].Score {
			return found[i].Score > found[j].Score
		}
		return found[i].R > found[j].R
	})
	var kept []circleControl
	for _, c := range found {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dup := false
		for _, p := range kept {
			if math.Hypot(c.X-p.X, c.Y-p.Y) < math.Max(c.R, p.R)*.5 {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, c)
			if len(kept) > 2048 {
				return nil, fmt.Errorf("too many closed circles to resolve safely")
			}
		}
	}
	for i := range kept {
		kept[i].X = kept[i].X/scale + float64(b.Min.X)
		kept[i].Y = kept[i].Y/scale + float64(b.Min.Y)
		kept[i].R /= scale
	}
	return kept, nil
}
