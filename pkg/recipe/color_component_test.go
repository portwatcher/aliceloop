package recipe

import (
	"math"
	"testing"
)

func validComponent() *ColorComponent {
	return &ColorComponent{Hue: [2]float64{330, 350}, MinSaturation: .7, MinValue: .7, MinArea: .0002, MaxArea: .02}
}

func TestColorComponentSchemaRequiresBoundedSignal(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*ROI)
	}{
		{"missing", func(r *ROI) { r.Component = nil }},
		{"hue NaN", func(r *ROI) { r.Component.Hue[0] = math.NaN() }},
		{"hue range", func(r *ROI) { r.Component.Hue[1] = 361 }},
		{"upper red alias", func(r *ROI) { r.Component.Hue = [2]float64{350, 360} }},
		{"lower red alias", func(r *ROI) { r.Component.Hue = [2]float64{360, 10} }},
		{"empty red alias", func(r *ROI) { r.Component.Hue = [2]float64{360, 0} }},
		{"empty hue", func(r *ROI) { r.Component.Hue = [2]float64{10, 10} }},
		{"saturation", func(r *ROI) { r.Component.MinSaturation = 1.1 }},
		{"value", func(r *ROI) { r.Component.MinValue = -.1 }},
		{"zero area", func(r *ROI) { r.Component.MinArea = 0 }},
		{"area range", func(r *ROI) { r.Component.MaxArea = .0001 }},
		{"infinite area", func(r *ROI) { r.Component.MaxArea = math.Inf(1) }},
		{"negative radius", func(r *ROI) { r.Component.ConnectRadius = -.01 }},
		{"large radius", func(r *ROI) { r.Component.ConnectRadius = .05001 }},
		{"infinite radius", func(r *ROI) { r.Component.ConnectRadius = math.Inf(1) }},
		{"NaN radius", func(r *ROI) { r.Component.ConnectRadius = math.NaN() }},
		{"threshold", func(r *ROI) { r.Threshold = .1 }},
		{"template", func(r *ROI) { r.Template = "scene.png" }},
		{"wrong type", func(r *ROI) { r.Type = "color" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			roi := ROI{Type: "color_component", Component: validComponent()}
			tc.edit(&roi)
			if err := roi.validateColorComponent(); err == nil {
				t.Fatal("invalid component accepted")
			}
		})
	}
	for _, radius := range []float64{0, .01, .02, .05} {
		spec := validComponent()
		spec.ConnectRadius = radius
		if err := spec.Validate(); err != nil {
			t.Fatalf("valid radius %v rejected: %v", radius, err)
		}
	}
	r, err := Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r.Perception.ROIs["signal"] = ROI{Rect: [4]float64{0, 0, 1, 1}, Type: "color_component", Component: validComponent()}
	if err = r.Validate(); err != nil {
		t.Fatal(err)
	}
	r.Navigation.HUDMarker = &HUDMarker{Marker: "signal"}
	r.Stages = []Stage{{ID: "approach", Navigate: &NavigateGoal{Target: TargetHUDMarker}}}
	if err = r.validateNavigate(r.Stages[0], LocalizerNone, SteeringGround); err == nil {
		t.Fatal("bearing-only arrival accepted")
	}
	r.Stages[0].Until = &Condition{ROI: "signal", NotEmpty: true}
	if err = r.validateNavigate(r.Stages[0], LocalizerNone, SteeringGround); err != nil {
		t.Fatal(err)
	}
}
