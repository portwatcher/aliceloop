package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
	"sort"
)

const (
	halfPixelMaxScenePixels    = 16 << 20
	halfPixelMaxTemplatePixels = 1 << 20
	halfPixelMaxCandidates     = 100000
)

type halfPixelPlane struct {
	w, h int
	px   []uint32
}

type halfPixelTemplate struct {
	size   image.Point
	points []image.Point
	px     []uint32
}

// MatchTemplatesHalfPixelContext searches the complete region at all four
// combinations of X/Y sampling phases 0 and 0.5. It preserves every template
// sample with alpha >= 50%, uses the unchanged RGB score and threshold, and
// suppresses duplicates only after collecting candidates from every phase.
// Box is the integer template-canvas rectangle; the actual sampled origin is
// Box.Min + (PhaseX, PhaseY). The entire canvas and any extra bilinear sampling
// row/column must fit inside the clipped region. No template edge is cropped.
//
// The opt-in API does not change MatchTemplatesContext. It bounds allocation
// to 16M scene pixels, 1M template pixels and 100,000 combined candidates.
// Overflow, cancellation or invalid input returns no partial matches.
func MatchTemplatesHalfPixelContext(ctx context.Context, img, template image.Image, region image.Rectangle, threshold float64, limit int) ([]TemplatePhaseMatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || template == nil || math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold <= 0 || threshold > 1 || limit < 1 || limit > 64 {
		return nil, fmt.Errorf("half-pixel matches need images, threshold in (0,1] and limit in 1–64")
	}
	region = region.Intersect(img.Bounds())
	tb := template.Bounds()
	if !boundedHalfPixelRect(region, halfPixelMaxScenePixels) || !boundedHalfPixelRect(tb, halfPixelMaxTemplatePixels) || tb.Dx() > region.Dx() || tb.Dy() > region.Dy() {
		return nil, fmt.Errorf("half-pixel template/ROI is empty, too large or does not fit")
	}
	tmpl, err := prepareHalfPixelTemplate(ctx, template)
	if err != nil {
		return nil, err
	}
	src, err := prepareHalfPixelScene(ctx, img, region)
	if err != nil {
		return nil, err
	}
	var candidates []TemplatePhaseMatch
	for hy := 0; hy <= 1; hy++ {
		for hx := 0; hx <= 1; hx++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// A phase whose additional footprint does not fit contributes no
			// candidates; an integer target touching the edge is still valid.
			if src.w-hx < tmpl.size.X || src.h-hy < tmpl.size.Y {
				continue
			}
			phase, err := halfPixelSamplePlane(ctx, src, hx, hy)
			if err != nil {
				return nil, err
			}
			candidates, err = searchHalfPixelPhase(ctx, phase, tmpl, region.Min, hx, hy, threshold, candidates)
			if err != nil {
				return nil, err
			}
		}
	}
	return suppressHalfPixelMatches(ctx, candidates, limit)
}

func boundedHalfPixelRect(r image.Rectangle, pixels int) bool {
	return r.Dx() > 0 && r.Dy() > 0 && r.Dx() <= pixels && r.Dy() <= pixels/r.Dx()
}

func prepareHalfPixelTemplate(ctx context.Context, img image.Image) (halfPixelTemplate, error) {
	b := img.Bounds()
	t := halfPixelTemplate{size: b.Size()}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return t, err
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			if (x-b.Min.X)%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return t, err
				}
			}
			r, g, blue, a := img.At(x, y).RGBA()
			if a < 0x8000 {
				continue
			}
			t.points = append(t.points, image.Pt(x-b.Min.X, y-b.Min.Y))
			t.px = append(t.px, r*4, g*4, blue*4)
		}
	}
	if err := ctx.Err(); err != nil {
		return t, err
	}
	if len(t.points) == 0 {
		return t, fmt.Errorf("template has no opaque pixels")
	}
	return t, nil
}

func prepareHalfPixelScene(ctx context.Context, img image.Image, b image.Rectangle) (halfPixelPlane, error) {
	p := halfPixelPlane{w: b.Dx(), h: b.Dy(), px: make([]uint32, 3*b.Dx()*b.Dy())}
	i := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return halfPixelPlane{}, err
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			if (x-b.Min.X)%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return halfPixelPlane{}, err
				}
			}
			r, g, blue, _ := img.At(x, y).RGBA()
			p.px[i], p.px[i+1], p.px[i+2] = r*4, g*4, blue*4
			i += 3
		}
	}
	return p, ctx.Err()
}

func halfPixelSamplePlane(ctx context.Context, src halfPixelPlane, hx, hy int) (halfPixelPlane, error) {
	if err := ctx.Err(); err != nil {
		return halfPixelPlane{}, err
	}
	if hx == 0 && hy == 0 {
		return src, ctx.Err()
	}
	p := halfPixelPlane{w: src.w - hx, h: src.h - hy}
	p.px = make([]uint32, 3*p.w*p.h)
	divisor := uint32((hx + 1) * (hy + 1))
	for y := 0; y < p.h; y++ {
		if err := ctx.Err(); err != nil {
			return halfPixelPlane{}, err
		}
		for x := 0; x < p.w; x++ {
			if x%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return halfPixelPlane{}, err
				}
			}
			for c := 0; c < 3; c++ {
				var sum uint32
				for dy := 0; dy <= hy; dy++ {
					for dx := 0; dx <= hx; dx++ {
						sum += src.px[3*((y+dy)*src.w+x+dx)+c]
					}
				}
				// Quarter-unit fixed point represents every half-grid RGB average
				// exactly; rounding cannot move a below-threshold score above it.
				p.px[3*(y*p.w+x)+c] = sum / divisor
			}
		}
	}
	return p, ctx.Err()
}

func searchHalfPixelPhase(ctx context.Context, src halfPixelPlane, t halfPixelTemplate, origin image.Point, hx, hy int, threshold float64, candidates []TemplatePhaseMatch) ([]TemplatePhaseMatch, error) {
	offsets := make([]int, len(t.points))
	for i, p := range t.points {
		offsets[i] = 3 * (p.Y*src.w + p.X)
	}
	denominator := int64(len(offsets)) * 3 * 65535 * 4
	maxDifference := int64((1 - threshold) * float64(denominator))
	for y := 0; y <= src.h-t.size.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x <= src.w-t.size.X; x++ {
			if x%64 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			base := 3 * (y*src.w + x)
			var difference int64
			for k, offset := range offsets {
				if k > 0 && k%1024 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
				i := base + offset
				difference += abs32(int32(src.px[i])-int32(t.px[3*k])) + abs32(int32(src.px[i+1])-int32(t.px[3*k+1])) + abs32(int32(src.px[i+2])-int32(t.px[3*k+2]))
				if difference > maxDifference {
					break
				}
			}
			if difference > maxDifference {
				continue
			}
			at := origin.Add(image.Pt(x, y))
			candidates = append(candidates, TemplatePhaseMatch{Box: image.Rectangle{Min: at, Max: at.Add(t.size)}, Score: 1 - float64(difference)/float64(denominator), PhaseX: float64(hx) / 2, PhaseY: float64(hy) / 2, Support: len(offsets)})
			if len(candidates) > halfPixelMaxCandidates {
				return nil, fmt.Errorf("half-pixel template matches are too dense")
			}
		}
	}
	return candidates, ctx.Err()
}

func suppressHalfPixelMatches(ctx context.Context, candidates []TemplatePhaseMatch, limit int) ([]TemplatePhaseMatch, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		if candidates[i].Box.Min.Y != candidates[j].Box.Min.Y {
			return candidates[i].Box.Min.Y < candidates[j].Box.Min.Y
		}
		return candidates[i].Box.Min.X < candidates[j].Box.Min.X
	})
	var out []TemplatePhaseMatch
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
				return nil, fmt.Errorf("half-pixel template matches exceed max_matches %d", limit)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
