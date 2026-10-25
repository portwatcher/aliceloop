package recipe

import "fmt"

// ColorComponent describes a connected visible color signal without a
// position, shape template or reference resolution. Areas are fractions of
// the declared ROI, and hue is a circular interval in degrees.
type ColorComponent struct {
	Hue           [2]float64 `yaml:"hue" json:"hue"`
	MinSaturation float64    `yaml:"min_saturation" json:"min_saturation"`
	MinValue      float64    `yaml:"min_value" json:"min_value"`
	MinArea       float64    `yaml:"min_area" json:"min_area"`
	MaxArea       float64    `yaml:"max_area" json:"max_area"`
	ConnectRadius float64    `yaml:"connect_radius,omitempty" json:"connect_radius,omitempty"`
}

func (c ColorComponent) Validate() error {
	for _, hue := range c.Hue {
		if !finite(hue) || hue < 0 || hue >= 360 {
			return fmt.Errorf("component.hue endpoints must be in [0,360) degrees; use 0 for red")
		}
	}
	if c.Hue[0] == c.Hue[1] {
		return fmt.Errorf("component.hue needs a nonempty interval")
	}
	for _, value := range []float64{c.MinSaturation, c.MinValue} {
		if !finite(value) || value < 0 || value > 1 {
			return fmt.Errorf("component saturation and value minima must be 0–1")
		}
	}
	if !finite(c.MinArea) || !finite(c.MaxArea) || c.MinArea <= 0 || c.MaxArea < c.MinArea || c.MaxArea > 1 {
		return fmt.Errorf("component area bounds need 0 < min_area <= max_area <= 1")
	}
	if !finite(c.ConnectRadius) || c.ConnectRadius < 0 || c.ConnectRadius > .05 {
		return fmt.Errorf("component.connect_radius must be 0–0.05 of the ROI shorter side")
	}
	return nil
}

func (roi ROI) validateColorComponent() error {
	if roi.Type != "color_component" {
		if roi.Component != nil {
			return fmt.Errorf("component requires color_component")
		}
		return nil
	}
	if roi.Component == nil {
		return fmt.Errorf("color_component requires component with HSV and area bounds")
	}
	if roi.Color != "" || roi.Tolerance != 0 || roi.Threshold != 0 || roi.Template != "" || roi.Model != "" {
		return fmt.Errorf("color_component uses component bounds, without color, tolerance, threshold, template or model")
	}
	return roi.Component.Validate()
}
