package cond

import (
	"reflect"
	"strings"
	"testing"
)

func decimalValue(s string) *string { return &s }

func TestNumericDeltaDriftAllowsOnlyRegenerationAboveTheExpectedChange(t *testing.T) {
	snapshot := NumericSnapshot{Values: map[string]string{"battery": "23"}}
	delta := NumericDelta{Snapshot: "before", ROI: "battery", Equals: NumericChange{Value: decimalValue("80")}, Drift: "2"}
	for after, ok := range map[string]bool{"103": true, "104": true, "105": true, "106": false, "102": false} {
		evidence, err := delta.Verify(map[string]string{"battery": after}, snapshot)
		if (err == nil) != ok || evidence.Drift != "2" {
			t.Fatalf("after %s: %+v %v", after, evidence, err)
		}
	}
	for _, bad := range []string{"-1", "x", "1/2"} {
		delta.Drift = bad
		if _, err := delta.Verify(map[string]string{"battery": "103"}, snapshot); err == nil {
			t.Fatalf("drift %q accepted", bad)
		}
	}
	delta.Drift = ""
	if _, err := delta.Verify(map[string]string{"battery": "104"}, snapshot); err == nil {
		t.Fatal("an exact check accepted regeneration")
	}
}

func TestNumericSnapshotCaptureRejectsIncompleteEvidenceAtomically(t *testing.T) {
	for _, invalid := range []string{"", "1/2", "count 3", "1,000", "NaN", "1e3", strings.Repeat("9", 129)} {
		snapshot, err := CaptureNumbers([]string{"first", "second"}, map[string]string{"first": "100", "second": invalid}, 1)
		if err == nil || snapshot.Values != nil {
			t.Fatalf("partial snapshot accepted %q: %+v %v", invalid, snapshot, err)
		}
	}
	readings := map[string]string{"amount": " 9007199254740993 ", "quantity": "2"}
	snapshot, err := CaptureNumbers([]string{"amount", "quantity"}, readings, 3)
	if err != nil || snapshot.Iteration != 3 || snapshot.Values["amount"] != "9007199254740993" {
		t.Fatalf("exact snapshot lost: %+v %v", snapshot, err)
	}
	readings["amount"] = "0"
	if snapshot.Values["amount"] != "9007199254740993" {
		t.Fatal("snapshot aliases current readings")
	}
	for _, names := range [][]string{nil, {"amount", "amount"}, {" "}} {
		if _, err := CaptureNumbers(names, readings, 0); err == nil {
			t.Fatalf("invalid snapshot names accepted %v", names)
		}
	}
}

func TestNumericDeltaVerifiesExactCapturedProductsAndConstants(t *testing.T) {
	snapshot := NumericSnapshot{Values: map[string]string{"owned": "9007199254740993", "cost": "0.1", "quantity": "3", "items": "2"}}
	for _, tc := range []struct {
		delta NumericDelta
		after string
	}{
		{NumericDelta{Snapshot: "before", ROI: "owned", Equals: NumericChange{AmountROI: "cost", FactorROI: "quantity", Sign: -1}}, "9007199254740992.7"},
		{NumericDelta{Snapshot: "before", ROI: "items", Equals: NumericChange{AmountROI: "quantity"}}, "5"},
		{NumericDelta{Snapshot: "before", ROI: "items", Equals: NumericChange{Value: decimalValue("1")}}, "3"},
		{NumericDelta{Snapshot: "before", ROI: "items", Equals: NumericChange{Value: decimalValue("0")}}, "2"},
	} {
		beforeCopy := map[string]string{}
		for k, v := range snapshot.Values {
			beforeCopy[k] = v
		}
		evidence, err := tc.delta.Verify(map[string]string{tc.delta.ROI: tc.after}, snapshot)
		if err != nil || evidence.Actual != evidence.Expected || !reflect.DeepEqual(snapshot.Values, beforeCopy) {
			t.Fatalf("exact delta rejected or baseline changed: %+v %v", evidence, err)
		}
	}
}

func TestNumericDeltaMismatchAndUnknownCannotSucceed(t *testing.T) {
	delta := NumericDelta{Snapshot: "before", ROI: "owned", Equals: NumericChange{AmountROI: "cost", FactorROI: "quantity", Sign: -1}}
	for _, mode := range []string{"mismatch", "current missing", "current pair", "baseline missing", "cost missing", "factor missing"} {
		snapshot := NumericSnapshot{Values: map[string]string{"owned": "200", "cost": "40", "quantity": "2"}}
		current := map[string]string{"owned": "120"}
		switch mode {
		case "mismatch":
			current["owned"] = "160"
		case "current missing":
			delete(current, "owned")
		case "current pair":
			current["owned"] = "120/200"
		case "baseline missing":
			delete(snapshot.Values, "owned")
		case "cost missing":
			delete(snapshot.Values, "cost")
		case "factor missing":
			delete(snapshot.Values, "quantity")
		}
		if _, err := delta.Verify(current, snapshot); err == nil {
			t.Fatalf("%s accepted", mode)
		}
	}
	for _, change := range []NumericChange{
		{}, {FactorROI: "quantity"}, {AmountROI: "cost", Sign: 2},
		{Value: decimalValue("1/2")}, {Value: decimalValue("1"), AmountROI: "cost"},
		{Value: decimalValue("1"), Sign: -1},
	} {
		if err := change.validate(); err == nil {
			t.Fatalf("unbounded change accepted %+v", change)
		}
	}
}
