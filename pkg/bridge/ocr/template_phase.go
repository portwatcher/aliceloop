package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
)

// TemplatePhaseMatch verifies every supported template sample against the
// current frame. Phase is the fractional part of the origin relative to Box.
// Bilinear scene sampling accounts for raster phase without changing the mask.
type TemplatePhaseMatch struct {
	Box            image.Rectangle
	Score          float64
	PhaseX, PhaseY float64
	Support        int
}

// RefineRegisteredTemplatePhase verifies an already registered target on a
// half-pixel grid within its existing 1–2 pixel uncertainty. It never locates
// from scratch, drops samples, lowers the threshold, or infers visibility.
func RefineRegisteredTemplatePhase(ctx context.Context, scene, target image.Image, predicted, region image.Rectangle, radius int, threshold float64) (TemplatePhaseMatch, bool, error) {
	if err := ctx.Err(); err != nil {
		return TemplatePhaseMatch{}, false, err
	}
	if scene == nil || target == nil || predicted.Empty() || predicted.Size() != target.Bounds().Size() || radius < 1 || radius > 2 || math.IsNaN(threshold) || threshold <= 0 || threshold > 1 {
		return TemplatePhaseMatch{}, false, fmt.Errorf("template phase verification needs matching bounds, 1–2 pixel uncertainty and a valid threshold")
	}
	type sample struct {
		at  image.Point
		rgb [3]float64
	}
	var samples []sample
	tb := target.Bounds()
	for y := 0; y < tb.Dy(); y++ {
		if err := ctx.Err(); err != nil {
			return TemplatePhaseMatch{}, false, err
		}
		for x := 0; x < tb.Dx(); x++ {
			r, g, b, a := target.At(tb.Min.X+x, tb.Min.Y+y).RGBA()
			if a >= 0x8000 {
				samples = append(samples, sample{image.Pt(x, y), [3]float64{float64(r), float64(g), float64(b)}})
			}
		}
	}
	if len(samples) == 0 {
		return TemplatePhaseMatch{}, false, fmt.Errorf("template phase verification needs opaque support")
	}
	region = region.Intersect(scene.Bounds())
	var best TemplatePhaseMatch
	var accepted []TemplateMatch
	found := false
	for hy := -2 * radius; hy <= 2*radius; hy++ {
		for hx := -2 * radius; hx <= 2*radius; hx++ {
			if err := ctx.Err(); err != nil {
				return TemplatePhaseMatch{}, false, err
			}
			dx, dy := float64(hx)/2, float64(hy)/2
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
			var difference float64
			for i, sample := range samples {
				if i%256 == 0 {
					if err := ctx.Err(); err != nil {
						return TemplatePhaseMatch{}, false, err
					}
				}
				pixel := phaseSample(scene, box.Min.Add(sample.at), fx, fy)
				for c := range pixel {
					difference += math.Abs(pixel[c] - sample.rgb[c])
				}
			}
			score := 1 - difference/(float64(len(samples))*3*65535)
			if score < threshold {
				continue
			}
			accepted = append(accepted, TemplateMatch{Score: score, Box: box})
			if !found || score > best.Score {
				best = TemplatePhaseMatch{box, score, fx, fy, len(samples)}
				found = true
			}
		}
	}
	if _, err := suppressMatches(ctx, accepted, 1); err != nil {
		return TemplatePhaseMatch{}, false, fmt.Errorf("template phase verification is ambiguous: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return TemplatePhaseMatch{}, false, err
	}
	return best, found, nil
}

func phaseSample(scene image.Image, at image.Point, fx, fy float64) [3]float64 {
	var out [3]float64
	for y := 0; y < 2; y++ {
		wy := 1 - fy
		if y == 1 {
			wy = fy
		}
		for x := 0; x < 2; x++ {
			wx := 1 - fx
			if x == 1 {
				wx = fx
			}
			if wx*wy == 0 {
				continue
			}
			r, g, b, _ := scene.At(at.X+x, at.Y+y).RGBA()
			for c, value := range [3]uint32{r, g, b} {
				out[c] += float64(value) * wx * wy
			}
		}
	}
	return out
}
