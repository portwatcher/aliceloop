package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
)

// VisibleTemplateMatch reports a local alignment of an already registered
// target. CommonScore uses exactly the same target samples for every candidate,
// excluding any sample the occluder could cover within the uncertainty window.
type VisibleTemplateMatch struct {
	Box                    image.Rectangle
	Score, CommonScore     float64
	Visible, Total, Common int
	PhaseX, PhaseY         float64
}

// RefineVisibleTemplate searches only the registration's bounded uncertainty.
// It neither locates a target from scratch nor relaxes its original threshold.
// It uses a fixed quarter-pixel grid. Candidate-specific visibility cannot
// inflate the score by dropping samples: common support excludes any sample
// whose bilinear footprint could intersect the occluder anywhere in the window.
func RefineVisibleTemplate(ctx context.Context, scene, target image.Image, predicted, region image.Rectangle, occluder image.Image, occluderBox image.Rectangle, angle float64, radius int, threshold float64) (VisibleTemplateMatch, bool, error) {
	if err := ctx.Err(); err != nil {
		return VisibleTemplateMatch{}, false, err
	}
	if scene == nil || radius < 1 || radius > 2 || math.IsNaN(threshold) || threshold <= 0 || threshold > 1 {
		return VisibleTemplateMatch{}, false, fmt.Errorf("visible refinement needs a frame, 1–2 pixel uncertainty and a valid threshold")
	}
	t, o, err := occlusionPlanes(target, predicted, occluder, occluderBox, angle)
	if err != nil {
		return VisibleTemplateMatch{}, false, err
	}
	region = region.Intersect(scene.Bounds())
	common := make([]bool, len(t.mask))
	total, commonCount := 0, 0
	for i, supported := range t.mask {
		if i%max(1, t.w) == 0 {
			if err := ctx.Err(); err != nil {
				return VisibleTemplateMatch{}, false, err
			}
		}
		if !supported {
			continue
		}
		total++
		clear := true
		for y := -radius; y <= radius && clear; y++ {
			for x := -radius; x <= radius; x++ {
				p := predicted.Min.Add(image.Pt(i%t.w+x, i/t.w+y)).Sub(occluderBox.Min)
				if p.X >= 0 && p.Y >= 0 && p.X < o.w && p.Y < o.h && o.mask[p.Y*o.w+p.X] {
					clear = false
					break
				}
			}
		}
		if clear {
			common[i] = true
			commonCount++
		}
	}
	minimum := max(8, int(math.Ceil(float64(total)*.1)))
	if commonCount < minimum {
		return VisibleTemplateMatch{}, false, nil
	}
	var best VisibleTemplateMatch
	var accepted []TemplateMatch
	found := false
	for y := -4 * radius; y <= 4*radius; y++ {
		for x := -4 * radius; x <= 4*radius; x++ {
			if err := ctx.Err(); err != nil {
				return VisibleTemplateMatch{}, false, err
			}
			dx, dy := float64(x)/4, float64(y)/4
			ix, iy := int(math.Floor(dx)), int(math.Floor(dy))
			fx, fy := dx-float64(ix), dy-float64(iy)
			box := predicted.Add(image.Pt(ix, iy))
			footprint := box
			if fx != 0 {
				footprint.Max.X++
			}
			if fy != 0 {
				footprint.Max.Y++
			}
			if !footprint.In(region) {
				continue
			}
			var difference, commonDifference float64
			visible, commonVisible := 0, 0
			for i, supported := range t.mask {
				if i%max(1, t.w) == 0 {
					if err := ctx.Err(); err != nil {
						return VisibleTemplateMatch{}, false, err
					}
				}
				if !supported {
					continue
				}
				at := box.Min.Add(image.Pt(i%t.w, i/t.w))
				if !uncoveredPhase(at, fx, fy, o, occluderBox) {
					continue
				}
				visible++
				pixel := phaseSample(scene, at, fx, fy)
				var delta float64
				for c := range pixel {
					delta += math.Abs(pixel[c] - float64(t.px[3*i+c]))
				}
				difference += delta
				if common[i] {
					commonVisible++
					commonDifference += delta
				}
			}
			if visible < minimum || commonVisible != commonCount || float64(total-visible)/float64(total) < .01 {
				continue
			}
			score := 1 - commonDifference/(float64(commonCount)*3*65535)
			visibleScore := 1 - difference/(float64(visible)*3*65535)
			if score < threshold || visibleScore < threshold {
				continue
			}
			accepted = append(accepted, TemplateMatch{Score: score, Box: box})
			if !found || score > best.CommonScore {
				best = VisibleTemplateMatch{box, visibleScore, score, visible, total, commonCount, fx, fy}
				found = true
			}
		}
	}
	if _, err := suppressMatches(ctx, accepted, 1); err != nil {
		return VisibleTemplateMatch{}, false, fmt.Errorf("visible refinement is ambiguous: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return VisibleTemplateMatch{}, false, err
	}
	return best, found, nil
}

// Every nonzero bilinear source weight must be outside the observed alpha
// support. A partly covered footprint cannot provide an unoccluded sample.
func uncoveredPhase(at image.Point, fx, fy float64, occluder rgbPlane, box image.Rectangle) bool {
	for y := 0; y < 2; y++ {
		if y == 1 && fy == 0 {
			continue
		}
		for x := 0; x < 2; x++ {
			if x == 1 && fx == 0 {
				continue
			}
			p := at.Add(image.Pt(x, y)).Sub(box.Min)
			if p.X >= 0 && p.Y >= 0 && p.X < occluder.w && p.Y < occluder.h && occluder.mask[p.Y*occluder.w+p.X] {
				return false
			}
		}
	}
	return true
}
