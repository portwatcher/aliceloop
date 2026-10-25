package ocr

import (
	"context"
	"fmt"
	"image"
)

// KeyHintCandidates finds compact, filled, bright neutral shapes across the
// whole frame. These are only proposals: callers must recognize the key on
// the same pixels and associate it with a unique full-screen text row. No
// candidate authorizes input by its color or position alone.
func KeyHintCandidates(ctx context.Context, img image.Image) ([]image.Rectangle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if img == nil || img.Bounds().Empty() {
		return nil, fmt.Errorf("key hints need a nonempty image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > (16<<20)/h {
		return nil, fmt.Errorf("key hint image exceeds pixel limit")
	}
	mask := make([]bool, w*h)
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			mask[y*w+x] = a >= 0x8000 && min(r, g, bl) >= 220*257 && max(r, g, bl)-min(r, g, bl) <= 25*257
		}
	}
	var out []image.Rectangle
	var queue []int32
	for p := range mask {
		if p%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if !mask[p] {
			continue
		}
		mask[p] = false
		queue = append(queue[:0], int32(p))
		left, right, top, bottom := p%w, p%w, p/w, p/w
		for i := 0; i < len(queue); i++ {
			if i%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			v := int(queue[i])
			x, y := v%w, v/w
			left, right, top, bottom = min(left, x), max(right, x), min(top, y), max(bottom, y)
			for yy := max(0, y-1); yy <= min(h-1, y+1); yy++ {
				for xx := max(0, x-1); xx <= min(w-1, x+1); xx++ {
					k := yy*w + xx
					if mask[k] {
						mask[k] = false
						queue = append(queue, int32(k))
					}
				}
			}
		}
		bw, bh := right-left+1, bottom-top+1
		ratio, fill := float64(bw)/float64(bh), float64(len(queue))/float64(bw*bh)
		if bh < max(6, h/100) || bh > h/12 || ratio < .65 || ratio > 1.6 || fill < .45 {
			continue
		}
		out = append(out, image.Rect(left+b.Min.X, top+b.Min.Y, right+1+b.Min.X, bottom+1+b.Min.Y))
		if len(out) > 128 {
			return nil, fmt.Errorf("too many key hint candidates")
		}
	}
	return out, nil
}
