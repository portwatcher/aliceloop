package recipe

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func compareCondition(op string) *Condition {
	return &Condition{Compare: &NumericCompare{LeftROI: "owned", RightROI: "required", Op: op}}
}

func TestNumericCompareExactValues(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		order       int
	}{
		{"12", "3", 1}, {"3", "12", -1}, {"+0003.00", "3", 0},
		{" -2.5\n", "-2.50", 0}, {"-2", "-1", -1}, {"0", "-0", 0},
		{"9007199254740993", "9007199254740992", 1},
		{"0.000000000000000000000000000001", "0", 1},
		{strings.Repeat("9", maxCompareNumberChars), "1", 1},
	} {
		for op, want := range map[string]bool{"eq": tc.order == 0, "ne": tc.order != 0, "lt": tc.order < 0, "lte": tc.order <= 0, "gt": tc.order > 0, "gte": tc.order >= 0} {
			if got := compareCondition(op).Match(map[string]string{"owned": tc.left, "required": tc.right}, ""); got != want {
				t.Errorf("%q %s %q = %t, want %t", tc.left, op, tc.right, got, want)
			}
		}
	}
}

func TestNumericCompareRejectsAmbiguousAndMissingReadings(t *testing.T) {
	invalid := []string{"", " \n", "40/183", "1/2", "quantity 40", "40 coins", "1,000", "1 000", "1\n2", "NaN", "Inf", "-Inf", "1e3", "0x10", ".5", "1.", "−2", "１２", "++2", "--2", "<2", strings.Repeat("1", maxCompareNumberChars+1)}
	for _, op := range []string{"eq", "ne", "lt", "lte", "gt", "gte"} {
		c := compareCondition(op)
		if c.Match(nil, "") || c.Match(map[string]string{"owned": "100"}, "") || c.Match(map[string]string{"required": "1"}, "") {
			t.Errorf("%s accepted a missing reading", op)
		}
		for _, bad := range invalid {
			for _, readings := range []map[string]string{{"owned": bad, "required": "1"}, {"owned": "1", "required": bad}} {
				if c.Match(readings, "") {
					t.Errorf("%s accepted ambiguous reading %q: %v", op, bad, readings)
				}
			}
		}
	}
	if compareCondition("unknown").Match(map[string]string{"owned": "1", "required": "1"}, "") {
		t.Fatal("an unknown operator matched")
	}
}

func numericCompareRecipe() *Recipe {
	r := &Recipe{Version: "1.0", Name: "compare_current_numbers", Target: Target{Driver: "sim"},
		Perception: Perception{ROIs: map[string]ROI{
			"owned": {Rect: [4]float64{0, 0, .5, 1}, Type: "ocr_number"}, "required": {Rect: [4]float64{.5, 0, .5, 1}, Type: "ocr_number"},
		}}, Goal: compareCondition("gte"), Choices: []Choice{{ID: "wait", Description: "Observe current quantities", Steps: []Step{{Action: "wait", DurationMS: 1}}}}}
	r.Defaults()
	return r
}

func TestNumericCompareValidationAndRoundTrip(t *testing.T) {
	r := numericCompareRecipe()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, encode := range []func(any) ([]byte, error){yaml.Marshal, json.Marshal} {
		data, err := encode(r)
		if err != nil {
			t.Fatal(err)
		}
		again, err := Parse(data)
		if err != nil || !reflect.DeepEqual(again.Goal, r.Goal) {
			t.Fatalf("compare round trip: %v %+v", err, again)
		}
	}
	for _, change := range []func(*NumericCompare){
		func(c *NumericCompare) { c.LeftROI = "" }, func(c *NumericCompare) { c.RightROI = " " },
		func(c *NumericCompare) { c.LeftROI = "unknown" }, func(c *NumericCompare) { c.RightROI = "unknown" },
		func(c *NumericCompare) { c.Op = "" }, func(c *NumericCompare) { c.Op = ">=" },
	} {
		c := compareCondition("gte")
		change(c.Compare)
		if c.Validate(r.Perception.ROIs) == nil {
			t.Fatalf("invalid compare accepted: %+v", c.Compare)
		}
	}
	for _, name := range []string{"owned", "required"} {
		for _, kind := range []string{"ocr_text", "screen_text", "color_fraction", "template", ""} {
			r := numericCompareRecipe()
			roi := r.Perception.ROIs[name]
			roi.Type = kind
			r.Perception.ROIs[name] = roi
			if r.Goal.Validate(r.Perception.ROIs) == nil {
				t.Fatalf("compare accepted %s type %q", name, kind)
			}
		}
	}
	if compareCondition("gte").Validate(nil) == nil {
		t.Fatal("public validation accepted undeclared numeric ROIs")
	}
	step := Step{Action: "wait_until", Until: compareCondition("gte"), TimeoutMS: 100}
	if err := step.Validate(); err != nil {
		t.Fatalf("standalone structural validation rejected valid comparison: %v", err)
	}
	r.Choices[0].Steps = []Step{step}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericCompareComposesAndTracksBothReferences(t *testing.T) {
	c := Condition{All: []Condition{*compareCondition("gte"), {Any: []Condition{*compareCondition("eq"), *compareCondition("gt")}}}}
	if refs := c.ROIs(); !reflect.DeepEqual(refs, []string{"owned", "required"}) {
		t.Fatalf("comparison references missing/duplicated: %v", refs)
	}
	if !c.Match(map[string]string{"owned": "5", "required": "4"}, "") || c.Match(map[string]string{"owned": "3", "required": "4"}, "") {
		t.Fatal("nested comparison conditions did not compose")
	}
	for _, name := range []string{"goal", "when", "until", "wait_until", "anomaly"} {
		t.Run(name, func(t *testing.T) {
			r := numericCompareRecipe()
			bad := compareCondition("gte")
			bad.Compare.RightROI = "missing"
			switch name {
			case "goal":
				r.Goal = bad
			case "when":
				r.Choices[0].When = bad
			case "until":
				r.Goal = nil
				r.Stages = []Stage{{ID: "stage", Until: bad}}
			case "wait_until":
				r.Choices[0].Steps = []Step{{Action: "wait_until", Until: bad, TimeoutMS: 100}}
			case "anomaly":
				r.Escalation = &Escalation{Anomalies: []Anomaly{{ID: "missing", When: *bad}}}
			}
			if err := r.Validate(); err == nil || !strings.Contains(err.Error(), `unknown ROI "missing"`) {
				t.Fatalf("%s missed comparator reference: %v", name, err)
			}
		})
	}
	r := numericCompareRecipe()
	r.Goal = nil
	r.Stages = []Stage{{ID: "first", Until: compareCondition("gte")}, {ID: "second", Until: compareCondition("gte")}}
	roi := r.Perception.ROIs["required"]
	roi.Stages = []string{"second"}
	r.Perception.ROIs["required"] = roi
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "outside its active stages") {
		t.Fatalf("stage completion missed inactive right operand: %v", err)
	}
}
