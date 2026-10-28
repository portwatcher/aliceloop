package cond

import "testing"

func TestInputGuardNeedsPositiveCurrentEvidence(t *testing.T) {
	rois := map[string]ROI{"screen": {Type: "ocr_text"}, "count": {Type: "ocr_number"}}
	one := 1.0
	for _, c := range []Condition{
		{ROI: "screen", Contains: "Claim"},
		{ROI: "count", Min: &one},
		{All: []Condition{{ROI: "screen", NotEmpty: true}, {ROI: "screen", NotContains: "Sold out"}}},
		{Any: []Condition{{ROI: "screen", Equals: "Claim"}, {ROI: "count", Min: &one}}},
	} {
		if err := c.ValidateInputGuard(rois); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	for _, c := range []Condition{
		{ROI: "screen", NotContains: "Sold out"},
		{ROI: "screen", Empty: true},
		{LastAction: "none"},
		{ROI: "screen", Min: &one},
		{Any: []Condition{{ROI: "screen", Contains: "Claim"}, {ROI: "screen", NotContains: "x"}}},
	} {
		if err := c.ValidateInputGuard(rois); err == nil {
			t.Fatalf("guard without positive current evidence accepted: %+v", c)
		}
	}
}

func TestInputGuardSeparatesFalseFromUnknown(t *testing.T) {
	rois := map[string]ROI{"screen": {Type: "ocr_text"}, "count": {Type: "ocr_number"}}
	one := 1.0
	c := Condition{All: []Condition{{ROI: "screen", Contains: "Claim"}, {ROI: "count", Min: &one}}}
	if ok, err := c.EvaluateInputGuard(map[string]string{"screen": "Claim", "count": "2"}, rois); err != nil || !ok {
		t.Fatalf("true guard: %v %v", ok, err)
	}
	if ok, err := c.EvaluateInputGuard(map[string]string{"screen": "Claim", "count": "0"}, rois); err != nil || ok {
		t.Fatalf("false guard: %v %v", ok, err)
	}
	for _, readings := range []map[string]string{{"screen": "Claim"}, {"screen": "Claim", "count": "2 left"}, {"screen": " ", "count": "2"}} {
		if _, err := c.EvaluateInputGuard(readings, rois); err == nil {
			t.Fatalf("unknown reading treated as evidence: %v", readings)
		}
	}
}

func TestMatchStrictNeedsOneCompleteDecimal(t *testing.T) {
	five := 5.0
	c := Condition{ROI: "count", Max: &five}
	if !c.Match(map[string]string{"count": "3 coins"}, "") || MatchStrict(c, map[string]string{"count": "3 coins"}) {
		t.Fatal("first-number extraction admitted a reading")
	}
	if !MatchStrict(c, map[string]string{"count": "5.00"}) || MatchStrict(c, map[string]string{"count": "5.01"}) {
		t.Fatal("exact bound misread")
	}
}
