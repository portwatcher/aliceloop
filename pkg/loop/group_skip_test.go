package loop

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func numericSkipRecipe() *recipe.Recipe {
	r := numericRecipe()
	five, six := 5.0, 6.0
	r.Stages[2].Repeat = &recipe.StageRepeat{From: "before", While: recipe.Condition{ROI: "items", Max: &five}, MaxIterations: 3, SkipWhen: &recipe.Condition{ROI: "items", Min: &six}}
	r.Stages = append(r.Stages, recipe.Stage{ID: "after", Until: &recipe.Condition{ROI: "phase", NotEmpty: true}})
	return r
}

func TestGroupSkipUsesPositiveCurrentEvidenceAndResumesWithoutFakeBaseline(t *testing.T) {
	d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
	d.items = "6"
	e := &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 5}
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || d.inputs != 0 {
		t.Fatalf("res=%+v err=%v inputs=%d", res, err, d.inputs)
	}
	p, err := recipe.LoadProgress(path)
	proof := p.GroupEntries["verify"]
	if err != nil || !proof.Skipped || proof.From != "before" || proof.Iteration != 1 || proof.Readings["items"] != "6" || len(p.NumericSnapshots) != 0 || p.StageIndex != 4 {
		t.Fatalf("proof=%+v progress=%+v err=%v", proof, p, err)
	}
	e = &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 5}
	if res, err = e.Run(context.Background()); err != nil || !res.Completed || d.inputs != 0 {
		t.Fatalf("resume=%+v err=%v inputs=%d", res, err, d.inputs)
	}
}

func TestGroupSkipUnknownNeverEntersOrSkips(t *testing.T) {
	for _, raw := range []string{"", " ", "6/6", "6 items"} {
		d := newNumericDriver()
		d.items = raw
		e := &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 5}
		res, err := e.Run(context.Background())
		if !errors.Is(err, ErrGroupEntryEvidence) || res.Completed || d.inputs != 0 || len(e.groupEntries) != 0 {
			t.Fatalf("raw=%q res=%+v err=%v inputs=%d", raw, res, err, d.inputs)
		}
	}
}

func TestGroupSkipFalsePreservesMandatoryDeltaOnPartialResume(t *testing.T) {
	d, path := newNumericDriver(), filepath.Join(t.TempDir(), "progress.json")
	d.mismatch = true
	e := &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 2}
	if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) || d.inputs != 1 {
		t.Fatal(err, d.inputs)
	}
	if d.items != "6" {
		t.Fatal("fixture did not reach skip condition after consumption")
	}
	e = &Engine{Recipe: numericSkipRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 5}
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrNumericEvidence) || res.Completed || d.inputs != 1 || e.groupEntries["verify"].Skipped {
		t.Fatalf("res=%+v err=%v entries=%v inputs=%d", res, err, e.groupEntries, d.inputs)
	}
}

func TestGroupEntryDecisionPersistsBeforeInputEvenAtUnfinishedFrom(t *testing.T) {
	r := repeatRecipe()
	roi := r.Perception.ROIs["remaining"]
	roi.Stages = nil
	r.Perception.ROIs["remaining"] = roi
	r.Stages[2].Repeat.SkipWhen = &recipe.Condition{ROI: "remaining", Equals: "0"}
	r.Stages[0].Until = &recipe.Condition{ROI: "phase", Equals: "never"}
	d, path := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 3}, filepath.Join(t.TempDir(), "state.json")
	d.onTap = func() {
		p, err := recipe.LoadProgress(path)
		if err != nil || p.GroupEntries["check"].From != "start" || p.GroupEntries["check"].Skipped {
			t.Fatalf("input before persisted admission: %+v err=%v", p, err)
		}
	}
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 1}
	if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) || len(d.order) != 1 {
		t.Fatal(err, d.order)
	}
	d.remaining = 0
	e = &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 1}
	res, err := e.Run(context.Background())
	if err == nil || res.Completed || e.groupEntries["check"].Skipped || e.stageIndex != 0 || len(d.order) != 1 {
		t.Fatalf("res=%+v err=%v entries=%v inputs=%v", res, err, e.groupEntries, d.order)
	}
}

func TestGroupSkipDoesNotReevaluateAfterFirstPass(t *testing.T) {
	r := repeatRecipe()
	roi := r.Perception.ROIs["remaining"]
	roi.Stages = nil
	r.Perception.ROIs["remaining"] = roi
	r.Stages[2].Repeat.SkipWhen = &recipe.Condition{ROI: "remaining", Equals: "2"}
	d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 3}
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || len(d.order) != 6 || e.groupEntries["check"].Skipped || e.repeatIterations["check"] != 3 {
		t.Fatalf("res=%+v err=%v inputs=%v", res, err, d.order)
	}
}

func TestGroupSkipCheckpointFailureAndSafetySendNoInput(t *testing.T) {
	for _, mode := range []string{"checkpoint", "safety"} {
		d := newNumericDriver()
		r := numericSkipRecipe()
		e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 5}
		if mode == "checkpoint" {
			e.StatePath = t.TempDir()
		} else {
			d.items = "6"
			r.Escalation.Anomalies = []recipe.Anomaly{{ID: "verification", When: recipe.Condition{ROI: "phase", Equals: "ready"}, NeedsUser: true}}
		}
		res, err := e.Run(context.Background())
		if err == nil || res.Completed || d.inputs != 0 {
			t.Fatalf("%s res=%+v err=%v inputs=%d", mode, res, err, d.inputs)
		}
		if mode == "safety" && (!strings.Contains(err.Error(), "user action required") || len(e.groupEntries) != 0) {
			t.Fatal(err, e.groupEntries)
		}
	}
}

func TestGroupEntryEvidenceRetainsObservedFrameAndDecision(t *testing.T) {
	for _, raw := range []string{"4", "6"} {
		bus := actor.NewBus[Event]()
		events, cancel := bus.Subscribe(4)
		e := &Engine{Recipe: numericSkipRecipe(), Bus: bus, repeatIterations: map[string]int{"verify": 1}}
		readings, png := map[string]string{"items": raw, "phase": "ready"}, []byte{1, 2, 3}
		skipped, err := e.observeGroupEntry(blackboard.WorldState{}, readings, png)
		if err != nil || skipped != (raw == "6") {
			t.Fatalf("raw=%s skipped=%t err=%v", raw, skipped, err)
		}
		// Subsequent controller captures and perception mutate their buffers.
		// The asynchronous evidence consumer must still see the entry decision.
		readings["items"], png[0] = "99", 99
		event := <-events
		var proof struct {
			Group string `json:"group"`
			recipe.GroupEntry
		}
		want := "group_entered"
		if skipped {
			want = "group_skipped"
		}
		if err := json.Unmarshal([]byte(event.Message), &proof); err != nil || event.Kind != want || event.Frame[0] != 1 || event.State.ROIReadings["items"] != raw || proof.Group != "verify" || proof.Readings["items"] != raw || len(proof.Readings) != 1 || proof.Skipped != skipped {
			t.Fatalf("raw=%s event=%+v proof=%+v err=%v", raw, event, proof, err)
		}
		cancel()
		bus.Close()
	}
}
