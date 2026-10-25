package ocr

import "context"

// expandColorSupport performs square dilation with two bounded sliding windows.
// Its output is used only for grouping. Linear work and two byte masks avoid
// a radius-squared search or an integral image with overflow-prone sum cells.
// The caller validates the dimensions and preserves the original support.
func expandColorSupport(ctx context.Context, original []bool, w, h, radius int) ([]bool, error) {
	horizontal := make([]bool, len(original))
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count := 0
		for x := 0; x < min(w, radius); x++ {
			if original[y*w+x] {
				count++
			}
		}
		for x := 0; x < w; x++ {
			if x%4096 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			if right := x + radius; right < w && original[y*w+right] {
				count++
			}
			if left := x - radius - 1; left >= 0 && original[y*w+left] {
				count--
			}
			horizontal[y*w+x] = count > 0
		}
	}
	expanded := make([]bool, len(original))
	counts := make([]int, w)
	for y := 0; y < min(h, radius); y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			if horizontal[y*w+x] {
				counts[x]++
			}
		}
	}
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := 0; x < w; x++ {
			if x%4096 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			if bottom := y + radius; bottom < h && horizontal[bottom*w+x] {
				counts[x]++
			}
			if top := y - radius - 1; top >= 0 && horizontal[top*w+x] {
				counts[x]--
			}
			expanded[y*w+x] = counts[x] > 0
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return expanded, nil
}
