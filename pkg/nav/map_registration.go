package nav

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
)

// MapRegistration is evidence of a translation of nearby map texture. It is
// not a new observation of the target and must not independently prove arrival.
type MapRegistration struct {
	Delta      image.Point
	Support    int
	Candidates int
	MeanScore  float64
	ResidualPx float64
}

type mapPatchMatch struct {
	at, delta image.Point
	score     float64
}

// RegisterMapTranslation compares current pixels with an immutable frame in
// which target was directly observed. Distributed, distinctive texture patches
// around that target must agree on one translation. The caller excludes moving
// markers/overlays and must separately prove that the projected target is now
// occluded. Never feed an inferred target back as a new reference observation.
//
// No asset, persistent feature map or route is learned. Changed scale, weak
// texture, competing correspondences and inconsistent movement fail closed.
func RegisterMapTranslation(ctx context.Context, previous, current image.Image, target image.Rectangle, previousExclude, currentExclude []image.Rectangle) (MapRegistration, error) {
	if err := ctx.Err(); err != nil {
		return MapRegistration{}, err
	}
	if previous == nil || current == nil || previous.Bounds().Empty() || previous.Bounds() != current.Bounds() {
		return MapRegistration{}, fmt.Errorf("map registration requires equal nonempty frame bounds")
	}
	bounds := previous.Bounds()
	if target.Empty() || !target.In(bounds) {
		return MapRegistration{}, fmt.Errorf("map registration requires an observed target inside the reference frame")
	}
	// Slightly smooth both captures before comparing texture. A subpixel map
	// pan can otherwise make antialiased edges disagree even at the nearest
	// integer translation. Color, uniqueness and spatial consensus remain
	// required; smoothing never supplies a missing observation.
	var err error
	previous, err = smoothMapFrame(ctx, previous)
	if err != nil {
		return MapRegistration{}, err
	}
	current, err = smoothMapFrame(ctx, current)
	if err != nil {
		return MapRegistration{}, err
	}
	side := max(24, min(64, max(target.Dx(), target.Dy())))
	searchRadius := max(24, min(bounds.Dx(), bounds.Dy())/6)
	center := target.Min.Add(target.Size().Div(2))
	var matches []mapPatchMatch
	candidates := 0
	for _, dy := range []int{-4, -2, 2, 4} {
		for _, dx := range []int{-4, -2, 2, 4} {
			if err := ctx.Err(); err != nil {
				return MapRegistration{}, err
			}
			at := center.Add(image.Pt(dx*side, dy*side))
			box := image.Rectangle{Min: at.Sub(image.Pt(side/2, side/2))}
			box.Max = box.Min.Add(image.Pt(side, side))
			if !box.In(bounds) || intersectsAny(box, previousExclude) || !box.Intersect(target).Empty() || !texturedMapPatch(previous, box) {
				continue
			}
			candidates++
			patch := image.NewRGBA(image.Rect(0, 0, side, side))
			draw.Draw(patch, patch.Bounds(), previous, box.Min, draw.Src)
			// Search below the required score too: a second plausible
			// correspondence must reject this patch, not silently lose to the
			// best. The matcher suppresses nearby samples of one occurrence.
			found, err := ocr.MatchTemplatesContext(ctx, current, patch, box.Inset(-searchRadius).Intersect(bounds), .94, 2)
			if ctx.Err() != nil {
				return MapRegistration{}, ctx.Err()
			}
			if err != nil || len(found) != 1 || found[0].Score < .97 || intersectsAny(found[0].Box, currentExclude) {
				continue
			}
			matches = append(matches, mapPatchMatch{at: at, delta: found[0].Box.Min.Sub(box.Min), score: found[0].Score})
		}
	}
	return mapTranslationConsensus(matches, candidates, side)
}

func smoothMapFrame(ctx context.Context, src image.Image) (*image.RGBA, error) {
	b := src.Bounds()
	input, horizontal, out := image.NewRGBA(b), image.NewRGBA(b), image.NewRGBA(b)
	draw.Draw(input, b, src, b.Min, draw.Src)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			i := input.PixOffset(x, y)
			left, right := input.PixOffset(max(b.Min.X, x-1), y), input.PixOffset(min(b.Max.X-1, x+1), y)
			for c := 0; c < 3; c++ {
				horizontal.Pix[i+c] = uint8((int(input.Pix[left+c]) + 2*int(input.Pix[i+c]) + int(input.Pix[right+c])) / 4)
			}
			horizontal.Pix[i+3] = 255
		}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			i := horizontal.PixOffset(x, y)
			up, down := horizontal.PixOffset(x, max(b.Min.Y, y-1)), horizontal.PixOffset(x, min(b.Max.Y-1, y+1))
			for c := 0; c < 3; c++ {
				out.Pix[i+c] = uint8((int(horizontal.Pix[up+c]) + 2*int(horizontal.Pix[i+c]) + int(horizontal.Pix[down+c])) / 4)
			}
			out.Pix[i+3] = 255
		}
	}
	return out, nil
}

func intersectsAny(box image.Rectangle, excluded []image.Rectangle) bool {
	for _, other := range excluded {
		if !box.Intersect(other).Empty() {
			return true
		}
	}
	return false
}

func texturedMapPatch(img image.Image, box image.Rectangle) bool {
	var sum, sum2 float64
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			v := (.299*float64(r) + .587*float64(g) + .114*float64(b)) / 257
			sum += v
			sum2 += v * v
		}
	}
	n := float64(box.Dx() * box.Dy())
	return sum2/n-(sum/n)*(sum/n) >= 64
}

func mapTranslationConsensus(matches []mapPatchMatch, candidates, side int) (MapRegistration, error) {
	result := MapRegistration{Candidates: candidates}
	if len(matches) < 6 || candidates < 6 {
		return result, fmt.Errorf("map registration needs at least six distinctive texture matches; found %d of %d", len(matches), candidates)
	}
	var best []mapPatchMatch
	for _, seed := range matches {
		var group []mapPatchMatch
		for _, m := range matches {
			if math.Hypot(float64(m.delta.X-seed.delta.X), float64(m.delta.Y-seed.delta.Y)) <= 2 {
				group = append(group, m)
			}
		}
		if len(group) > len(best) {
			best = group
		}
	}
	if len(best) < 6 || len(best)*4 < candidates*3 {
		return result, fmt.Errorf("map registration translations disagree: %d of %d patches", len(best), candidates)
	}
	xs, ys := make([]int, len(best)), make([]int, len(best))
	span := image.Rectangle{Min: best[0].at, Max: best[0].at.Add(image.Pt(1, 1))}
	for i, m := range best {
		xs[i], ys[i] = m.delta.X, m.delta.Y
		span = span.Union(image.Rectangle{Min: m.at, Max: m.at.Add(image.Pt(1, 1))})
	}
	// One small neighborhood (or a text row) is insufficient evidence that
	// the surrounding map translated as a whole.
	if span.Dx() < 4*side || span.Dy() < 4*side {
		return result, fmt.Errorf("map registration support is not spatially distributed")
	}
	sort.Ints(xs)
	sort.Ints(ys)
	result.Delta = image.Pt(xs[len(xs)/2], ys[len(ys)/2])
	for _, m := range best {
		d := math.Hypot(float64(m.delta.X-result.Delta.X), float64(m.delta.Y-result.Delta.Y))
		result.ResidualPx = math.Max(result.ResidualPx, d)
		result.MeanScore += m.score
	}
	result.Support, result.MeanScore = len(best), result.MeanScore/float64(len(best))
	if result.ResidualPx > 2 {
		return MapRegistration{}, fmt.Errorf("map registration residual exceeds two pixels")
	}
	return result, nil
}
