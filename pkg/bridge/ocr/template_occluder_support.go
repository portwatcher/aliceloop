package ocr

import (
	"context"
	"fmt"
	"image"
	"math"
)

// OccluderPossibleSupport conservatively transforms an original alpha mask.
// Matching keeps only fully supported resized pixels; visibility must instead
// exclude every pixel to which the observed occluder can contribute. Positive
// bilinear scale/rotation footprints are united without changing the angle,
// adding a dilation radius, or consulting target colors or mismatch scores.
func OccluderPossibleSupport(ctx context.Context, original image.Image, size image.Point, angle float64) (*image.Alpha, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if original == nil || size.X <= 0 || size.Y <= 0 || math.IsNaN(angle) || math.IsInf(angle, 0) {
		return nil, fmt.Errorf("possible occluder support needs a source, positive size and finite angle")
	}
	b := original.Bounds()
	w, h := b.Dx(), b.Dy()
	maxInt := int(^uint(0) >> 1)
	if w <= 0 || h <= 0 || w == maxInt || h == maxInt || w+1 > maxInt/(h+1) || size.X > maxInt/size.Y {
		return nil, fmt.Errorf("possible occluder support dimensions overflow indexing")
	}
	// A summed-area table answers whether a resampling footprint contains any
	// original support. It preserves even tiny nonzero alpha contributions that
	// an eight-bit interpolated alpha value could round down to zero.
	stride := w + 1
	sums := make([]int, stride*(h+1))
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		row := 0
		for x := 0; x < w; x++ {
			_, _, _, a := original.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a > 0 {
				row++
			}
			sums[(y+1)*stride+x+1] = sums[y*stride+x+1] + row
		}
	}
	scaled := make([]bool, size.X*size.Y)
	for y := 0; y < size.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		top, bottom := positiveScaleFootprint(y, h, size.Y)
		for x := 0; x < size.X; x++ {
			left, right := positiveScaleFootprint(x, w, size.X)
			count := sums[bottom*stride+right] - sums[top*stride+right] - sums[bottom*stride+left] + sums[top*stride+left]
			scaled[y*size.X+x] = count > 0
		}
	}
	out := image.NewAlpha(image.Rectangle{Max: size})
	cx, cy := float64(size.X-1)/2, float64(size.Y-1)/2
	sin, cos := math.Sincos(angle * math.Pi / 180)
	for y := 0; y < size.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < size.X; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			sx, sy := cx+dx*cos+dy*sin, cy-dx*sin+dy*cos
			// Avoid treating floating-point noise at exact quarter turns as a
			// nonzero interpolation weight on an unrelated neighboring pixel.
			if math.Abs(sx-math.Round(sx)) < 1e-10 {
				sx = math.Round(sx)
			}
			if math.Abs(sy-math.Round(sy)) < 1e-10 {
				sy = math.Round(sy)
			}
			for yy := int(math.Floor(sy)); yy <= int(math.Ceil(sy)); yy++ {
				for xx := int(math.Floor(sx)); xx <= int(math.Ceil(sx)); xx++ {
					if xx >= 0 && yy >= 0 && xx < size.X && yy < size.Y && scaled[yy*size.X+xx] {
						out.Pix[y*out.Stride+x] = 255
					}
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Positive triangle-filter support matches the bilinear scaler, whose filter
// widens for downsampling. Endpoint weights are zero and are excluded.
func positiveScaleFootprint(at, source, destination int) (int, int) {
	scale := float64(source) / float64(destination)
	center, radius := (float64(at)+.5)*scale-.5, math.Max(1, scale)
	left := int(math.Floor(center-radius)) + 1
	right := int(math.Ceil(center + radius))
	return max(0, left), min(source, right)
}
