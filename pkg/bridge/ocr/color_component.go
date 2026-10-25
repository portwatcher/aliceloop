package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// ColorComponent is one visible color signal or a connected group of fragments.
// Pixels counts original matching pixels rather than the surrounding box's area.
type ColorComponent struct {
	Box      image.Rectangle
	Pixels   int
	Fraction float64
}

// ErrAmbiguousColorComponent means that several current components satisfy the
// declared bounds; none may be selected as a navigation target.
var ErrAmbiguousColorComponent = errors.New("color component signal is ambiguous: multiple components meet its bounds")

// UniqueColorComponent finds all components that meet the declared HSV and
// area bounds. None is an absent signal; multiple qualifying components are
// ambiguous and return an error. It never chooses a largest or first match.
func UniqueColorComponent(ctx context.Context, img image.Image, region image.Rectangle, spec recipe.ColorComponent) (ColorComponent, bool, error) {
	if err := ctx.Err(); err != nil {
		return ColorComponent{}, false, err
	}
	if err := spec.Validate(); err != nil {
		return ColorComponent{}, false, err
	}
	if img == nil {
		return ColorComponent{}, false, fmt.Errorf("color component needs a frame")
	}
	region = region.Intersect(img.Bounds())
	if region.Empty() {
		return ColorComponent{}, false, fmt.Errorf("color component ROI is empty")
	}
	w, h := region.Dx(), region.Dy()
	if w <= 0 || h <= 0 || w > int(^uint(0)>>1)/h {
		return ColorComponent{}, false, fmt.Errorf("color component ROI dimensions overflow pixel indexing")
	}
	mask := make([]bool, w*h)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return ColorComponent{}, false, err
		}
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(x+region.Min.X, y+region.Min.Y).RGBA()
			hue, saturation, value := rgbHSV(r, g, b)
			inHue := hue >= spec.Hue[0] && hue <= spec.Hue[1]
			if spec.Hue[0] > spec.Hue[1] {
				inHue = hue >= spec.Hue[0] || hue <= spec.Hue[1]
			}
			mask[y*w+x] = a != 0 && inHue && saturation >= spec.MinSaturation && value >= spec.MinValue
		}
	}
	// Expanded support only associates nearby fragments. It must never add to
	// the reported area or bounds, which always describe original HSV matches.
	original := mask
	if spec.ConnectRadius > 0 {
		radius := int(math.Ceil(spec.ConnectRadius * float64(min(w, h))))
		var err error
		mask, err = expandColorSupport(ctx, original, w, h, radius)
		if err != nil {
			return ColorComponent{}, false, err
		}
	}
	var result ColorComponent
	found := false
	queue := make([]int, 0, 1024)
	for index := 0; index < len(mask); index++ {
		if index%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return ColorComponent{}, false, err
			}
		}
		if !mask[index] {
			continue
		}
		mask[index] = false
		queue = append(queue[:0], index)
		box := image.Rectangle{}
		pixels := 0
		for head := 0; head < len(queue); head++ {
			if head%4096 == 0 {
				if err := ctx.Err(); err != nil {
					return ColorComponent{}, false, err
				}
			}
			at := queue[head]
			x, y := at%w, at/w
			if spec.ConnectRadius == 0 || original[at] {
				pixels++
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx < 0 || ny < 0 || nx >= w || ny >= h {
						continue
					}
					next := ny*w + nx
					if mask[next] {
						mask[next] = false
						queue = append(queue, next)
					}
				}
			}
		}
		fraction := float64(pixels) / float64(len(mask))
		if fraction < spec.MinArea || fraction > spec.MaxArea {
			continue
		}
		if found {
			return ColorComponent{}, false, ErrAmbiguousColorComponent
		}
		found = true
		result = ColorComponent{Box: box.Add(region.Min), Pixels: pixels, Fraction: fraction}
	}
	if err := ctx.Err(); err != nil {
		return ColorComponent{}, false, err
	}
	return result, found, nil
}

func rgbHSV(r, g, b uint32) (hue, saturation, value float64) {
	rf, gf, bf := float64(r)/65535, float64(g)/65535, float64(b)/65535
	hi, lo := math.Max(rf, math.Max(gf, bf)), math.Min(rf, math.Min(gf, bf))
	delta := hi - lo
	value = hi
	if hi == 0 {
		return
	}
	saturation = delta / hi
	if delta == 0 {
		return
	}
	switch hi {
	case rf:
		hue = math.Mod((gf-bf)/delta, 6)
	case gf:
		hue = (bf-rf)/delta + 2
	default:
		hue = (rf-gf)/delta + 4
	}
	hue *= 60
	if hue < 0 {
		hue += 360
	}
	return
}
