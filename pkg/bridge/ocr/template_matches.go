package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
)

// TemplateMatch is one distinct occurrence of a template in captured pixels.
type TemplateMatch struct {
	Score float64
	Box   image.Rectangle
}

// MatchTemplatesContext finds all sufficiently similar occurrences, suppressing
// overlapping detections of the same icon. It fails instead of silently dropping
// candidates at the limit: truncation could change a later nearest selection.
// Unlike the single-best search, its fixed threshold permits early rejection of
// each position without discarding weaker but still valid occurrences.
func MatchTemplatesContext(ctx context.Context, img, template image.Image, region image.Rectangle, threshold float64, limit int) ([]TemplateMatch, error) {
	if math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold <= 0 || threshold > 1 || limit < 1 || limit > 64 {
		return nil, fmt.Errorf("template matches need threshold in (0,1] and limit in 1–64")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if tb.Empty() || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return nil, fmt.Errorf("template does not fit ROI")
	}
	src, tmpl := toPlane(img, region), rotatedPlane(template, 0)
	var offsets []int
	var pixels []int32
	for y := 0; y < tmpl.h; y++ {
		for x := 0; x < tmpl.w; x++ {
			k := y*tmpl.w + x
			if !tmpl.mask[k] {
				continue
			}
			offsets = append(offsets, 3*(y*src.w+x))
			pixels = append(pixels, tmpl.px[3*k:3*k+3]...)
		}
	}
	if len(offsets) == 0 {
		return nil, fmt.Errorf("template has no opaque pixels")
	}
	denominator := int64(len(offsets)) * 3 * 65535
	maxDifference := int64((1 - threshold) * float64(denominator))
	var candidates []TemplateMatch
	for y := 0; y <= src.h-tmpl.h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x <= src.w-tmpl.w; x++ {
			base := 3 * (y*src.w + x)
			var difference int64
			for k, offset := range offsets {
				i := base + offset
				difference += abs32(src.px[i]-pixels[3*k]) + abs32(src.px[i+1]-pixels[3*k+1]) + abs32(src.px[i+2]-pixels[3*k+2])
				if difference > maxDifference {
					break
				}
			}
			if difference > maxDifference {
				continue
			}
			at := region.Min.Add(image.Pt(x, y))
			candidates = append(candidates, TemplateMatch{1 - float64(difference)/float64(denominator), image.Rectangle{Min: at, Max: at.Add(tb.Size())}})
			// A nearly uniform template/scene can otherwise allocate one entry
			// per screen pixel; such a match cannot safely locate a target.
			if len(candidates) > 100000 {
				return nil, fmt.Errorf("template matches are too dense")
			}
		}
	}
	return suppressMatches(ctx, candidates, limit)
}

func suppressMatches(ctx context.Context, candidates []TemplateMatch, limit int) ([]TemplateMatch, error) {
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Box.Min.Y != candidates[j].Box.Min.Y {
			return candidates[i].Box.Min.Y < candidates[j].Box.Min.Y
		}
		return candidates[i].Box.Min.X < candidates[j].Box.Min.X
	})
	var out []TemplateMatch
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		suppressed := false
		for _, kept := range out {
			overlap := candidate.Box.Intersect(kept.Box)
			area := overlap.Dx() * overlap.Dy()
			union := candidate.Box.Dx()*candidate.Box.Dy() + kept.Box.Dx()*kept.Box.Dy() - area
			if float64(area) > .3*float64(union) {
				suppressed = true
				break
			}
		}
		if !suppressed {
			out = append(out, candidate)
			if len(out) > limit {
				return nil, fmt.Errorf("template matches exceed max_matches %d", limit)
			}
		}
	}
	return out, nil
}
