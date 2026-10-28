package cond

import (
	"reflect"
	"strings"
	"testing"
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

func TestNumericCompareValidation(t *testing.T) {
	rois := map[string]ROI{"owned": {Type: "ocr_number"}, "required": {Type: "ocr_number"}}
	if err := compareCondition("gte").Validate(rois); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*NumericCompare){
		func(c *NumericCompare) { c.LeftROI = "" }, func(c *NumericCompare) { c.RightROI = " " },
		func(c *NumericCompare) { c.LeftROI = "unknown" }, func(c *NumericCompare) { c.RightROI = "unknown" },
		func(c *NumericCompare) { c.Op = "" }, func(c *NumericCompare) { c.Op = ">=" },
	} {
		c := compareCondition("gte")
		change(c.Compare)
		if c.Validate(rois) == nil {
			t.Fatalf("invalid compare accepted: %+v", c.Compare)
		}
	}
	for _, kind := range []string{"ocr_text", "template", ""} {
		typed := map[string]ROI{"owned": {Type: "ocr_number"}, "required": {Type: kind}}
		if compareCondition("gte").Validate(typed) == nil {
			t.Fatalf("compare accepted type %q", kind)
		}
	}
	if compareCondition("gte").Validate(nil) == nil {
		t.Fatal("validation accepted undeclared numeric ROIs")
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
	bad := compareCondition("gte")
	bad.Compare.RightROI = "missing"
	rois := map[string]ROI{"owned": {Type: "ocr_number"}, "required": {Type: "ocr_number"}}
	if err := (Condition{All: []Condition{*bad}}).Validate(rois); err == nil || !strings.Contains(err.Error(), `unknown ROI "missing"`) {
		t.Fatalf("nested comparator reference missed: %v", err)
	}
}
