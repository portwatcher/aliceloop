package recipe

import "testing"

func TestTextGroupValidatesCaptureIndex(t *testing.T) {
	for _, roi := range []ROI{
		{Type: "ocr_number", TextGroup: 1},
		{Type: "ocr_number", TextGroup: -1},
		{Type: "ocr_number", TextPattern: `[0-9]+`, TextGroup: 1},
		{Type: "ocr_number", TextPattern: `([0-9]+)/([0-9]+)`, TextGroup: 3},
		{Type: "screen_text", TextPattern: `([0-9]+)`, TextGroup: 1},
		{Type: "color", TextPattern: `([0-9]+)`, TextGroup: 1},
	} {
		r, err := Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		roi.Rect = [4]float64{0, 0, 1, 1}
		r.Perception.ROIs["invalid"] = roi
		if r.Validate() == nil {
			t.Errorf("accepted invalid capture: %+v", roi)
		}
	}
	for _, group := range []int{0, 1, 2} {
		r, err := Load("../../examples/zzz_daily.alice.yaml")
		if err != nil {
			t.Fatal(err)
		}
		r.Perception.ROIs["pair"] = ROI{Type: "ocr_number", Rect: [4]float64{0, 0, 1, 1}, TextPattern: `^([0-9]+)/([0-9]+)$`, TextGroup: group}
		if err := r.Validate(); err != nil {
			t.Errorf("group %d: %v", group, err)
		}
	}
}
