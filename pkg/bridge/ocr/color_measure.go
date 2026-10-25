package ocr

import (
	"fmt"
	"image"
	"math"
)

// ColorFraction reads color coverage even when it is zero. With an axis it
// counts columns (horizontal) or rows (vertical) whose matching fraction meets
// minCoverage, reducing sensitivity to text drawn over a colored meter.
// Coverage alone cannot establish that the meter is present.
func ColorFraction(img image.Image, region image.Rectangle, spec string, tolerance float64, axis string, minCoverage float64) (float64, image.Rectangle, error) {
	if axis == "" {
		return MatchColor(img, region, spec, tolerance)
	}
	if axis != "horizontal" && axis != "vertical" {
		return 0, image.Rectangle{}, fmt.Errorf("invalid color axis %q", axis)
	}
	region = region.Intersect(img.Bounds())
	if region.Empty() {
		return 0, image.Rectangle{}, fmt.Errorf("color ROI is empty")
	}
	if minCoverage == 0 {
		minCoverage = .1
	}
	if math.IsNaN(minCoverage) || minCoverage <= 0 || minCoverage > 1 {
		return 0, image.Rectangle{}, fmt.Errorf("minimum coverage must be in (0,1]")
	}
	count, matched := region.Dx(), 0
	if axis == "vertical" {
		count = region.Dy()
	}
	var box image.Rectangle
	for i := 0; i < count; i++ {
		slice := region
		if axis == "horizontal" {
			slice.Min.X, slice.Max.X = region.Min.X+i, region.Min.X+i+1
		} else {
			slice.Min.Y, slice.Max.Y = region.Min.Y+i, region.Min.Y+i+1
		}
		score, pixels, err := MatchColor(img, slice, spec, tolerance)
		if err != nil {
			return 0, image.Rectangle{}, err
		}
		if score >= minCoverage {
			matched++
			box = box.Union(pixels)
		}
	}
	return float64(matched) / float64(count), box, nil
}

// ColorRank returns every equal slice's matching fraction. It leaves selection
// and evidence requirements to SelectColorRank so both can be tested separately.
func ColorRank(img image.Image, region image.Rectangle, spec string, tolerance float64, parts int, axis string) ([]float64, []image.Rectangle, error) {
	if parts < 2 || parts > 16 || (axis != "horizontal" && axis != "vertical") {
		return nil, nil, fmt.Errorf("color rank needs 2–16 parts and an axis")
	}
	region = region.Intersect(img.Bounds())
	span := region.Dy()
	if axis == "horizontal" {
		span = region.Dx()
	}
	if span < parts {
		return nil, nil, fmt.Errorf("color rank slices are empty")
	}
	scores, boxes := make([]float64, parts), make([]image.Rectangle, parts)
	for i := range scores {
		slice := region
		if axis == "horizontal" {
			slice.Min.X, slice.Max.X = region.Min.X+i*span/parts, region.Min.X+(i+1)*span/parts
		} else {
			slice.Min.Y, slice.Max.Y = region.Min.Y+i*span/parts, region.Min.Y+(i+1)*span/parts
		}
		var err error
		scores[i], _, err = MatchColor(img, slice, spec, tolerance)
		if err != nil {
			return nil, nil, err
		}
		boxes[i] = slice
	}
	return scores, boxes, nil
}

// SelectColorRank returns a one-based index only when one slice differs by at
// least minGap from every other slice and all reference slices meet their
// bounds. A tie, absent UI, or partially hidden reference yields zero.
func SelectColorRank(scores []float64, order string, minGap float64, referenceMin, referenceMax *float64) (int, float64) {
	if len(scores) < 2 || (order != "min" && order != "max") || math.IsNaN(minGap) || minGap <= 0 || minGap > 1 {
		return 0, 0
	}
	if (order == "min" && referenceMin == nil) || (order == "max" && referenceMax == nil) {
		return 0, 0
	}
	for _, bound := range []*float64{referenceMin, referenceMax} {
		if bound != nil && (math.IsNaN(*bound) || *bound < 0 || *bound > 1) {
			return 0, 0
		}
	}
	best := 0
	for i, score := range scores {
		if math.IsNaN(score) || score < 0 || score > 1 {
			return 0, 0
		}
		if (order == "min" && score < scores[best]) || (order == "max" && score > scores[best]) {
			best = i
		}
	}
	gap := 1.0
	for i, score := range scores {
		if i == best {
			continue
		}
		if (referenceMin != nil && score < *referenceMin) || (referenceMax != nil && score > *referenceMax) {
			return 0, 0
		}
		gap = math.Min(gap, math.Abs(score-scores[best]))
	}
	if gap < minGap {
		return 0, 0
	}
	return best + 1, gap
}
