package ocr

import (
	"context"
	"image"
	"math"
)

func transparentPlane(p rgbPlane) bool {
	for _, opaque := range p.mask {
		if !opaque {
			return true
		}
	}
	return false
}

// summedRGB provides exact channel sums, used only as lower bounds on RGB
// absolute differences. All visible template samples still decide the score.
type summedRGB struct {
	w  int
	px []int64
}

func sumRGB(ctx context.Context, p rgbPlane) (summedRGB, error) {
	s := summedRGB{w: p.w + 1, px: make([]int64, 3*(p.w+1)*(p.h+1))}
	for y := 0; y < p.h; y++ {
		if err := ctx.Err(); err != nil {
			return summedRGB{}, err
		}
		var row [3]int64
		for x := 0; x < p.w; x++ {
			a, b := 3*((y+1)*s.w+x+1), 3*(y*p.w+x)
			for c := 0; c < 3; c++ {
				row[c] += int64(p.px[b+c])
				s.px[a+c] = s.px[a-3*s.w+c] + row[c]
			}
		}
	}
	return s, nil
}

type maskRect struct {
	// Integral-image offsets for top left, top right, bottom left, bottom right.
	tl, tr, bl, br int
	rgb            [3]int64
}

// maskRectangles partitions up to eight large, disjoint rectangles of visible
// pixels. The triangle inequality gives a cheap, conservative rejection test:
// abs(sum(scene)-sum(template)) <= sum(abs(scene-template)). Uncovered pixels
// only weaken the bound; they never exclude a possible match.
func maskRectangles(p rgbPlane, stride int) []maskRect {
	mask := make([]bool, p.w*p.h)
	for i := range mask {
		mask[i] = p.mask == nil || p.mask[i]
	}
	var out []maskRect
	for len(out) < 8 {
		box := largestMaskRectangle(mask, p.w, p.h)
		if box.Empty() {
			break
		}
		r := maskRect{tl: 3 * (box.Min.Y*stride + box.Min.X), tr: 3 * (box.Min.Y*stride + box.Max.X),
			bl: 3 * (box.Max.Y*stride + box.Min.X), br: 3 * (box.Max.Y*stride + box.Max.X)}
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				i := y*p.w + x
				mask[i] = false
				for c := 0; c < 3; c++ {
					r.rgb[c] += int64(p.px[3*i+c])
				}
			}
		}
		out = append(out, r)
	}
	return out
}

func largestMaskRectangle(mask []bool, w, h int) image.Rectangle {
	heights := make([]int, w+1)
	var best image.Rectangle
	area := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if mask[y*w+x] {
				heights[x]++
			} else {
				heights[x] = 0
			}
		}
		stack := make([]int, 0, w+1)
		for x := 0; x <= w; x++ {
			for len(stack) > 0 && heights[stack[len(stack)-1]] > heights[x] {
				i := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				left := 0
				if len(stack) > 0 {
					left = stack[len(stack)-1] + 1
				}
				if n := (x - left) * heights[i]; n > area {
					area = n
					best = image.Rect(left, y+1-heights[i], x, y+1)
				}
			}
			stack = append(stack, x)
		}
	}
	return best
}

func maskedSearch(ctx context.Context, src rgbPlane, tmpls []rgbPlane, best float64, at image.Point, bestK int) (float64, image.Point, int, error) {
	if err := ctx.Err(); err != nil {
		return 0, image.Point{}, 0, err
	}
	if best == 1 { // A full-resolution seed already attains the maximum.
		return best, at, bestK, nil
	}
	integral, err := sumRGB(ctx, src)
	if err != nil {
		return 0, image.Point{}, 0, err
	}
	for k, t := range tmpls {
		var offsets []int
		var pixels []int32
		for y := 0; y < t.h; y++ {
			for x := 0; x < t.w; x++ {
				i := y*t.w + x
				if t.mask != nil && !t.mask[i] {
					continue
				}
				offsets = append(offsets, 3*(y*src.w+x))
				pixels = append(pixels, t.px[3*i:3*i+3]...)
			}
		}
		if len(offsets) == 0 {
			continue
		}
		n := float64(len(offsets)) * 3 * 65535
		// One unit of slack avoids floating-point rounding rejecting a score
		// equal to the seed; the final score comparison remains authoritative.
		limit := int64(math.Ceil((1-best)*n)) + 1
		rects := maskRectangles(t, integral.w)
		for y := 0; y <= src.h-t.h; y++ {
			if err := ctx.Err(); err != nil {
				return 0, image.Point{}, 0, err
			}
			for x := 0; x <= src.w-t.w; x++ {
				base := 3 * (y*integral.w + x)
				var lower int64
				for _, r := range rects {
					for c := 0; c < 3; c++ {
						v := integral.px[base+r.br+c] - integral.px[base+r.bl+c] - integral.px[base+r.tr+c] + integral.px[base+r.tl+c] - r.rgb[c]
						if v < 0 {
							v = -v
						}
						lower += v
					}
					if lower >= limit {
						break
					}
				}
				if lower >= limit {
					continue
				}
				base = 3 * (y*src.w + x)
				var sum int64
				for j, off := range offsets {
					o := base + off
					sum += abs32(src.px[o]-pixels[3*j]) + abs32(src.px[o+1]-pixels[3*j+1]) + abs32(src.px[o+2]-pixels[3*j+2])
					if sum >= limit {
						break
					}
				}
				if sum < limit {
					if score := 1 - float64(sum)/n; score > best {
						best, at, bestK = score, image.Pt(x, y), k
						limit = int64(math.Ceil((1-best)*n)) + 1
						if best == 1 {
							return best, at, bestK, nil
						}
					}
				}
			}
		}
	}
	return best, at, bestK, nil
}
