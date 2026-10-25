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
}

// RefineVisibleTemplate searches only the registration's bounded uncertainty.
// It neither locates a target from scratch nor relaxes its original threshold.
// Candidate-specific visibility cannot inflate the score by dropping samples.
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
	common := make([]int, 0, len(t.mask))
	total := 0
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
			common = append(common, i)
		}
	}
	minimum := max(8, int(math.Ceil(float64(total)*.1)))
	if len(common) < minimum {
		return VisibleTemplateMatch{}, false, nil
	}
	var best VisibleTemplateMatch
	var accepted []TemplateMatch
	found := false
	for y := -radius; y <= radius; y++ {
		for x := -radius; x <= radius; x++ {
			if err := ctx.Err(); err != nil {
				return VisibleTemplateMatch{}, false, err
			}
			box := predicted.Add(image.Pt(x, y))
			if !box.In(region) {
				continue
			}
			covered, err := TemplateOcclusion(target, box, occluder, occluderBox, angle)
			if err != nil {
				return VisibleTemplateMatch{}, false, err
			}
			if covered < .01 {
				continue
			}
			var difference int64
			for _, i := range common {
				at := box.Min.Add(image.Pt(i%t.w, i/t.w))
				r, g, b, _ := scene.At(at.X, at.Y).RGBA()
				difference += abs32(int32(r)-t.px[3*i]) + abs32(int32(g)-t.px[3*i+1]) + abs32(int32(b)-t.px[3*i+2])
			}
			score := 1 - float64(difference)/(float64(len(common))*3*65535)
			if score < threshold {
				continue
			}
			visibleScore, visible, _, err := TemplateVisibleScore(scene, target, box, occluder, occluderBox, angle)
			if err != nil {
				return VisibleTemplateMatch{}, false, err
			}
			if visible < minimum || visibleScore < threshold {
				continue
			}
			accepted = append(accepted, TemplateMatch{Score: score, Box: box})
			if !found || score > best.CommonScore {
				best = VisibleTemplateMatch{box, visibleScore, score, visible, total, len(common)}
				found = true
			}
		}
	}
	if _, err := suppressMatches(ctx, accepted, 1); err != nil {
		return VisibleTemplateMatch{}, false, fmt.Errorf("visible refinement is ambiguous: %w", err)
	}
	return best, found, nil
}
