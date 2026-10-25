package ocr

import (
	"fmt"
	"image"
	"math"
)

// TemplateOcclusion returns the fraction of the target's visible support
// covered by an already located occluder's rotated alpha support. It does
// not locate either object or infer occlusion from bounding boxes alone.
func TemplateOcclusion(target image.Image, targetBox image.Rectangle, occluder image.Image, occluderBox image.Rectangle, angle float64) (float64, error) {
	t, o, err := occlusionPlanes(target, targetBox, occluder, occluderBox, angle)
	if err != nil {
		return 0, err
	}
	visible, covered := 0, 0
	for y := 0; y < t.h; y++ {
		for x := 0; x < t.w; x++ {
			if !t.mask[y*t.w+x] {
				continue
			}
			visible++
			p := targetBox.Min.Add(image.Pt(x, y)).Sub(occluderBox.Min)
			if p.X >= 0 && p.Y >= 0 && p.X < o.w && p.Y < o.h && o.mask[p.Y*o.w+p.X] {
				covered++
			}
		}
	}
	return float64(covered) / float64(visible), nil
}

// TemplateVisibleScore scores the target samples that the occluder's alpha
// support does not cover, using the matcher's normalized absolute RGB error.
// Zero remaining samples return score zero; callers must examine the count.
func TemplateVisibleScore(scene, target image.Image, targetBox image.Rectangle, occluder image.Image, occluderBox image.Rectangle, angle float64) (score float64, visible, total int, err error) {
	if scene == nil || !targetBox.In(scene.Bounds()) {
		return 0, 0, 0, fmt.Errorf("visible target must fit the current frame")
	}
	t, o, err := occlusionPlanes(target, targetBox, occluder, occluderBox, angle)
	if err != nil {
		return 0, 0, 0, err
	}
	var difference int64
	for y := 0; y < t.h; y++ {
		for x := 0; x < t.w; x++ {
			i := y*t.w + x
			if !t.mask[i] {
				continue
			}
			total++
			at := targetBox.Min.Add(image.Pt(x, y))
			p := at.Sub(occluderBox.Min)
			if p.X >= 0 && p.Y >= 0 && p.X < o.w && p.Y < o.h && o.mask[p.Y*o.w+p.X] {
				continue
			}
			r, g, b, _ := scene.At(at.X, at.Y).RGBA()
			difference += abs32(int32(r)-t.px[3*i]) + abs32(int32(g)-t.px[3*i+1]) + abs32(int32(b)-t.px[3*i+2])
			visible++
		}
	}
	if visible != 0 {
		score = 1 - float64(difference)/(float64(visible)*3*65535)
	}
	return score, visible, total, nil
}

func occlusionPlanes(target image.Image, targetBox image.Rectangle, occluder image.Image, occluderBox image.Rectangle, angle float64) (rgbPlane, rgbPlane, error) {
	if target == nil || occluder == nil || targetBox.Size() != target.Bounds().Size() || occluderBox.Size() != occluder.Bounds().Size() || math.IsNaN(angle) || math.IsInf(angle, 0) {
		return rgbPlane{}, rgbPlane{}, fmt.Errorf("occlusion needs matching template bounds and a finite angle")
	}
	t, o := rotatedPlane(target, 0), rotatedPlane(occluder, angle)
	if !hasOpaqueSamples(t) || !hasOpaqueSamples(o) || !transparentPlane(rotatedPlane(occluder, 0)) {
		return rgbPlane{}, rgbPlane{}, fmt.Errorf("occlusion needs visible target support and an alpha-masked occluder")
	}
	return t, o, nil
}
