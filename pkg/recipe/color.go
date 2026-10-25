package recipe

import "fmt"

// ColorRank identifies a distinct slice relative to repeated neighboring UI
// elements. Reference bounds and a minimum gap keep absent/ambiguous UI empty.
type ColorRank struct {
	Parts        int      `yaml:"parts" json:"parts"`
	Axis         string   `yaml:"axis" json:"axis"`
	Order        string   `yaml:"order" json:"order"`
	MinGap       float64  `yaml:"min_gap" json:"min_gap"`
	ReferenceMin *float64 `yaml:"reference_min,omitempty" json:"reference_min,omitempty"`
	ReferenceMax *float64 `yaml:"reference_max,omitempty" json:"reference_max,omitempty"`
}

func (roi ROI) validateColorMeasure() error {
	if roi.ColorAxis != "" || roi.MinCoverage != 0 {
		if roi.Type != "color_fraction" || (roi.ColorAxis != "horizontal" && roi.ColorAxis != "vertical") {
			return fmt.Errorf("color_axis and min_coverage require color_fraction with horizontal or vertical color_axis")
		}
	}
	if !finite(roi.MinCoverage) || roi.MinCoverage < 0 || roi.MinCoverage > 1 {
		return fmt.Errorf("min_coverage must be 0–1")
	}
	if (roi.Type == "color_fraction" || roi.Type == "color_rank") && roi.Threshold != 0 {
		return fmt.Errorf("color measurements use min/max conditions or rank bounds, without threshold")
	}
	if roi.Type != "color_rank" {
		if roi.Rank != nil {
			return fmt.Errorf("rank requires color_rank")
		}
		return nil
	}
	r := roi.Rank
	if r == nil || r.Parts < 2 || r.Parts > 16 || (r.Axis != "horizontal" && r.Axis != "vertical") || (r.Order != "min" && r.Order != "max") {
		return fmt.Errorf("color_rank needs rank with 2–16 parts, horizontal/vertical axis, and min/max order")
	}
	if !finite(r.MinGap) || r.MinGap <= 0 || r.MinGap > 1 {
		return fmt.Errorf("rank.min_gap must be in (0,1]")
	}
	if (r.Order == "min" && r.ReferenceMin == nil) || (r.Order == "max" && r.ReferenceMax == nil) {
		return fmt.Errorf("rank min order needs reference_min; max order needs reference_max")
	}
	for _, bound := range []*float64{r.ReferenceMin, r.ReferenceMax} {
		if bound != nil && (!finite(*bound) || *bound < 0 || *bound > 1) {
			return fmt.Errorf("rank reference bounds must be 0–1")
		}
	}
	if r.ReferenceMin != nil && r.ReferenceMax != nil && *r.ReferenceMin > *r.ReferenceMax {
		return fmt.Errorf("rank reference_min exceeds reference_max")
	}
	return nil
}
