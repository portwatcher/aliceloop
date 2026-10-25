package loop

import (
	"context"
	"errors"
	"image"
	"slices"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type stageDriver struct {
	*sim.Driver
	done    map[int]bool
	order   []int
	confirm bool
}

func (d *stageDriver) RecognizeROI(_ context.Context, _ image.Image, rect [4]float64, _ string) (string, []bridge.TextBlock, error) {
	if d.done[int(rect[0])] {
		return "已完成", nil, nil
	}
	return "", nil, nil
}
func (d *stageDriver) Tap(_ context.Context, x, _ int) error {
	stage := (x + 50) / 100
	d.order = append(d.order, stage)
	if d.confirm {
		d.done[stage] = true
	}
	return nil
}

func stagedRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "verified_daily", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{}}}
	for i, name := range []string{"coffee", "scratch", "video", "battery"} {
		n := i + 1
		r.Perception.ROIs[name] = recipe.ROI{Rect: [4]float64{float64(n), 0, 1, 1}, Type: "ocr_text"}
		stage := recipe.Stage{ID: name}
		if n < 4 {
			stage.Until = &recipe.Condition{ROI: name, Contains: "已完成"}
		}
		r.Stages = append(r.Stages, stage)
		r.Choices = append(r.Choices, recipe.Choice{ID: name, Stage: name, When: &recipe.Condition{ROI: name, Empty: true}, Complete: n == 4, Steps: []recipe.Step{{Action: "tap", X: n * 100, Y: 100}}})
	}
	r.Defaults()
	return r
}

func TestStagesAdvanceOnlyAfterObservedCompletion(t *testing.T) {
	for _, skipCoffee := range []bool{false, true} {
		d := &stageDriver{Driver: sim.New(nil, 4), done: map[int]bool{1: skipCoffee}, confirm: true}
		e := &Engine{Recipe: stagedRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 8}
		res, err := e.Run(context.Background())
		want := []int{1, 2, 3, 4}
		if skipCoffee {
			want = want[1:]
		}
		if err != nil || !res.Completed || res.StagesCompleted != 4 || !slices.Equal(d.order, want) {
			t.Fatalf("result=%+v err=%v order=%v", res, err, d.order)
		}
	}
	r := stagedRecipe()
	r.Choices[0].Steps = append(r.Choices[0].Steps, recipe.Step{Action: "tap", X: 900, Y: 100})
	dInterrupted := &stageDriver{Driver: sim.New(nil, 4), done: map[int]bool{}, confirm: true}
	resInterrupted, errInterrupted := (&Engine{Recipe: r, Driver: dInterrupted, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 8}).Run(context.Background())
	if errInterrupted != nil || !resInterrupted.Completed || !slices.Equal(dInterrupted.order, []int{1, 2, 3, 4}) {
		t.Fatalf("continued an already completed stage: result=%+v err=%v order=%v", resInterrupted, errInterrupted, dInterrupted.order)
	}
	d := &stageDriver{Driver: sim.New(nil, 4), done: map[int]bool{}}
	e := &Engine{Recipe: stagedRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrTickLimit) || res.Completed || !slices.Equal(d.order, []int{1, 1, 1}) {
		t.Fatalf("advanced without confirmation: %+v err=%v order=%v", res, err, d.order)
	}
}

func TestStageValidationRejectsEarlyCompletion(t *testing.T) {
	r := stagedRecipe()
	r.Choices[0].Complete = true
	if r.Validate() == nil {
		t.Fatal("early stage can finish the entire routine")
	}
	r = stagedRecipe()
	r.Choices[0].Stage = "missing"
	if r.Validate() == nil {
		t.Fatal("unknown stage accepted")
	}
	r = stagedRecipe()
	r.Stages[0].Until = nil
	if r.Validate() == nil {
		t.Fatal("unverified intermediate stage accepted")
	}
}

func TestNewStageReobservesItsScopedROI(t *testing.T) {
	r := stagedRecipe()
	for name, roi := range r.Perception.ROIs {
		roi.Stages = []string{name}
		r.Perception.ROIs[name] = roi
	}
	// Lottery is already complete but is invisible to coffee's observation.
	d := &stageDriver{Driver: sim.New(nil, 4), done: map[int]bool{2: true}, confirm: true}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 8}).Run(context.Background())
	if err != nil || !res.Completed || !slices.Equal(d.order, []int{1, 3, 4}) {
		t.Fatalf("acted on stale stage readings: result=%+v err=%v order=%v", res, err, d.order)
	}
}
