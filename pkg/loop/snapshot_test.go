package loop

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestNumericHistoryRejectsOldIterationAndMissingCurrentReading(t *testing.T) {
	r := repeatRecipe()
	checks := []recipe.NumericDelta{{Snapshot: "start", ROI: "remaining", Equals: recipe.NumericChange{Value: numberLiteral("-1")}}}
	h := numericHistory{}
	if err := h.capture("start", []string{"remaining"}, map[string]string{"remaining": "3"}, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := h.verify(r, map[string]int{"check": 1}, checks, map[string]string{"remaining": "2"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		count    int
		readings map[string]string
	}{{2, map[string]string{"remaining": "2"}}, {1, nil}, {0, map[string]string{"remaining": "2"}}} {
		if _, err := h.verify(r, map[string]int{"check": tc.count}, checks, tc.readings); !errors.Is(err, ErrNumericEvidence) {
			t.Fatalf("stale/unknown evidence accepted: %v", err)
		}
	}
	if err := h.capture("start", []string{"remaining"}, map[string]string{"remaining": "2/3"}, 2); !errors.Is(err, ErrNumericEvidence) || h.snapshots["start"].Iteration != 1 {
		t.Fatal("failed capture replaced baseline", err)
	}
	if err := h.capture("start", []string{"remaining"}, map[string]string{"remaining": "2"}, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := h.verify(r, map[string]int{"check": 2}, checks, map[string]string{"remaining": "1"}); err != nil {
		t.Fatal(err)
	}
}

func numberLiteral(s string) *string { return &s }

func TestNumericStagesRecaptureOnlyObservedSourceInEachRepeatPass(t *testing.T) {
	r := repeatRecipe()
	roi := r.Perception.ROIs["remaining"]
	roi.Stages = nil
	r.Perception.ROIs["remaining"] = roi
	r.Stages[0].Snapshot = []string{"remaining"}
	r.Stages[1].VerifyDelta = []recipe.NumericDelta{{Snapshot: "start", ROI: "remaining", Equals: recipe.NumericChange{Value: numberLiteral("-1")}}}
	d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 3}
	path := filepath.Join(t.TempDir(), "progress.json")
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 5}
	if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) {
		t.Fatal(err)
	}
	p, err := recipe.LoadProgress(path)
	if err != nil || p.StageIndex != 0 || p.RepeatIterations["check"] != 2 || p.NumericSnapshots["start"].Iteration != 1 {
		t.Fatalf("progress=%+v error=%v", p, err)
	}
	e = &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 30, Resume: true}
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || len(d.order) != 6 || e.numbers.snapshots["start"].Iteration != 3 || e.numbers.snapshots["start"].Values["remaining"] != "1" {
		t.Fatalf("result=%+v error=%v history=%+v inputs=%v", res, err, e.numbers, d.order)
	}
	// Missing previous-pass evidence at a return jump is an inconsistent
	// checkpoint too; restoring may not treat it as a fresh run.
	p.NumericSnapshots = nil
	e.stageIndex = p.StageIndex
	if err = e.restoreRepeatProgress(&p); err != nil {
		t.Fatal(err)
	}
	if err = e.restoreNumericProgress(p); !errors.Is(err, ErrNumericEvidence) {
		t.Fatalf("missing previous pass accepted: %v", err)
	}
}

func TestNumericStageDoesNotUseBlackboardHistoricalNumbers(t *testing.T) {
	e := &Engine{Recipe: numericRecipe()}
	state := blackboard.WorldState{ROIReadings: map[string]string{"phase": "ready", "owned": "10", "cost": "2.5", "count": "2", "items": "4"}}
	if changed, err := e.verifyStage(state, map[string]string{"phase": "ready"}, nil, false); !errors.Is(err, ErrNumericEvidence) || changed || e.stageIndex != 0 {
		t.Fatalf("historical capture advanced: %v %v", changed, err)
	}
}

func TestNumericStageEvidenceRetainsExactReadingsAndSourceFrame(t *testing.T) {
	bus := actor.NewBus[Event]()
	defer bus.Close()
	events, cancel := bus.Subscribe(10)
	defer cancel()
	e := &Engine{Recipe: numericRecipe(), Bus: bus}
	readings := map[string]string{"phase": "ready", "owned": "10", "cost": "2.5", "count": "2", "items": "4"}
	png := []byte{1, 2, 3}
	if err := e.verifyNumericStage(e.Recipe.Stages[0], blackboard.WorldState{}, readings, png); err != nil {
		t.Fatal(err)
	}
	png[0] = 99
	event := <-events
	if event.Kind != "numeric_snapshot" || event.Frame[0] != 1 {
		t.Fatalf("snapshot evidence changed: %+v", event)
	}
	readings["owned"], readings["items"] = "6", "6"
	if err := e.verifyNumericStage(e.Recipe.Stages[2], blackboard.WorldState{}, readings, png); !errors.Is(err, ErrNumericEvidence) {
		t.Fatal(err)
	}
	event = <-events
	var evidence []recipe.DeltaEvidence
	if err := json.Unmarshal([]byte(event.Message), &evidence); err != nil || event.Kind != "numeric_delta" || len(evidence) != 1 || evidence[0].Before != "10" || evidence[0].Actual != "-4" || evidence[0].Expected != "-5" {
		t.Fatalf("mismatch evidence=%+v err=%v", event, err)
	}
}
