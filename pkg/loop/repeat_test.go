package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type repeatFrame struct {
	image.Image
	phase, remaining string
}

type repeatDriver struct {
	*sim.Driver
	phase     string
	remaining int
	invalid   string
	order     []int
	closed    bool
	stall     bool
	onTap     func()
}

func (d *repeatDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	im, png, err := d.Driver.Screencap(ctx)
	count := fmt.Sprint(d.remaining)
	if d.invalid != "" && d.phase == "checked" {
		count = d.invalid
	}
	return &repeatFrame{Image: im, phase: d.phase, remaining: count}, png, err
}

func (d *repeatDriver) RecognizeROI(_ context.Context, im image.Image, rect [4]float64, _ string) (string, []bridge.TextBlock, error) {
	f := im.(*repeatFrame)
	if rect[0] == 0 {
		return f.phase, nil, nil
	}
	return f.remaining, nil, nil
}

func (d *repeatDriver) Tap(_ context.Context, x, _ int) error {
	x = ((x + 50) / 100) * 100
	d.order = append(d.order, x)
	if d.onTap != nil {
		d.onTap()
	}
	if d.stall {
		return nil
	}
	switch x {
	case 100:
		d.phase = "working"
	case 200:
		d.remaining--
		d.phase = "checked"
	}
	return nil
}

func (d *repeatDriver) Close() error {
	d.closed = true
	return d.Driver.Close()
}

func repeatRecipe() *recipe.Recipe {
	one := 1.0
	r := &recipe.Recipe{Version: "1.0", Name: "bounded_observed_groups", Target: recipe.Target{Driver: "sim"},
		Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
			"phase":     {Type: "ocr_text", Rect: [4]float64{0, 0, .5, 1}},
			"remaining": {Type: "ocr_number", Rect: [4]float64{.5, 0, .5, 1}, Stages: []string{"check", "done"}},
		}},
		Stages: []recipe.Stage{
			{ID: "start", Until: &recipe.Condition{ROI: "phase", Equals: "working"}},
			{ID: "work", Until: &recipe.Condition{ROI: "phase", Equals: "checked"}},
			{ID: "check", Until: &recipe.Condition{ROI: "phase", Equals: "checked"}, Repeat: &recipe.StageRepeat{From: "start", While: recipe.Condition{ROI: "remaining", Min: &one}, MaxIterations: 3}},
			{ID: "done", Until: &recipe.Condition{ROI: "remaining", Equals: "0"}},
		}, Choices: []recipe.Choice{
			{ID: "start_work", Stage: "start", When: &recipe.Condition{ROI: "phase", NotContains: "working"}, Steps: []recipe.Step{{Action: "tap", X: 100, Y: 100}}},
			{ID: "perform_work", Stage: "work", When: &recipe.Condition{ROI: "phase", Equals: "working"}, Steps: []recipe.Step{{Action: "tap", X: 200, Y: 100}}},
		}, Escalation: &recipe.Escalation{StopOnly: true, NoChangeRepeats: 3}}
	r.Defaults()
	return r
}

func TestStageRepeatUsesFreshCountsAndStopsAtZero(t *testing.T) {
	d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 3}
	e := &Engine{Recipe: repeatRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || !d.closed || !slices.Equal(d.order, []int{100, 200, 100, 200, 100, 200}) || e.repeatIterations["check"] != 3 {
		t.Fatalf("result=%+v error=%v order=%v iterations=%v", res, err, d.order, e.repeatIterations)
	}
}

func TestStageRepeatLimitAndInvalidEvidenceNeverDeclareSuccess(t *testing.T) {
	for _, tc := range []struct {
		name, invalid string
		remaining     int
		want          error
	}{
		{"limit", "", 5, ErrRepeatLimit},
		{"missing", " ", 3, ErrRepeatEvidence},
		{"ambiguous", "2/3", 3, ErrRepeatEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: tc.remaining, invalid: tc.invalid}
			e := &Engine{Recipe: repeatRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}
			res, err := e.Run(context.Background())
			if !errors.Is(err, tc.want) || res.Completed || !d.closed {
				t.Fatalf("result=%+v error=%v", res, err)
			}
			wantInputs := 2
			if tc.want == ErrRepeatLimit {
				wantInputs = 6
			}
			if len(d.order) != wantInputs {
				t.Fatalf("continued after unsafe branch: %v", d.order)
			}
		})
	}
}

func TestStageRepeatCheckpointRetainsBoundAcrossResume(t *testing.T) {
	r, path := repeatRecipe(), filepath.Join(t.TempDir(), "state.json")
	d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 5}
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 5}
	if res, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) || res.Completed {
		t.Fatalf("partial=%+v error=%v", res, err)
	}
	p, err := recipe.LoadProgress(path)
	if err != nil || p.RepeatIterations["check"] != 2 || p.StageIndex != 0 {
		t.Fatalf("checkpoint=%+v error=%v", p, err)
	}
	e = &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 30}
	if res, err := e.Run(context.Background()); !errors.Is(err, ErrRepeatLimit) || res.Completed || len(d.order) != 6 {
		t.Fatalf("resumed=%+v error=%v order=%v", res, err, d.order)
	}
	p.RepeatIterations = nil
	if err := recipe.SaveProgress(path, p); err != nil {
		t.Fatal(err)
	}
	d.closed = false
	e = &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 30}
	if _, err := e.Run(context.Background()); err == nil || d.closed {
		t.Fatalf("missing counters accepted: %v", err)
	}
}

func TestStageRepeatNeverUsesBlackboardHistoryAndResetsLegState(t *testing.T) {
	e := &Engine{Recipe: repeatRecipe(), stageIndex: 2, repeatIterations: map[string]int{"check": 1}, nav: &navLoop{leg: "start", mapAnchor: &mapTargetAnchor{}, observed: true}, ui: uiProgress{stage: 0, repeats: 2}}
	e.nav.tracker = nav.NewTracker(nav.TrackerConfig{}, 77)
	e.nav.tracker.PositionKnown, e.nav.tracker.HeadingKnown, e.nav.tracker.Stuck = true, true, true
	e.nav.lastKnown, e.nav.fixes = true, 99
	e.nav.lastCmd = &nav.Command{YawPx: 500}
	state := blackboard.WorldState{ROIReadings: map[string]string{"phase": "checked", "remaining": "2"}}
	changed, err := e.verifyStage(state, map[string]string{"phase": "checked"}, nil, false)
	if changed || !errors.Is(err, ErrRepeatEvidence) || e.stageIndex != 2 {
		t.Fatalf("stale count used: %v %v", changed, err)
	}
	changed, err = e.verifyStage(state, state.ROIReadings, nil, false)
	if !changed || err != nil || e.stageIndex != 0 || e.nav.leg != "" || e.nav.mapAnchor != nil || e.nav.observed || e.ui.repeats != 0 {
		t.Fatalf("old iteration survived: changed=%v error=%v nav=%+v ui=%+v", changed, err, e.nav, e.ui)
	}
	if e.nav.tracker.HeadingKnown || e.nav.tracker.PositionKnown || e.nav.tracker.Stuck || e.nav.lastCmd != nil || e.nav.fixes != 0 || e.nav.lastKnown {
		t.Fatalf("old pose/search state survived: %+v %+v", e.nav, e.nav.tracker)
	}
}

func TestStageRepeatResumeRejectsChangedRecipeLimits(t *testing.T) {
	r, path := repeatRecipe(), filepath.Join(t.TempDir(), "state.json")
	d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 5}
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, MaxTicks: 5}
	if _, err := e.Run(context.Background()); !errors.Is(err, ErrTickLimit) {
		t.Fatal(err)
	}
	r.Stages[2].Repeat.MaxIterations = 10
	e = &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, StatePath: path, Resume: true, MaxTicks: 30}
	if _, err := e.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "different recipe") {
		t.Fatalf("changed limit reused old progress: %v", err)
	}
}

func TestStageRepeatRetainsStopOnlyAndCancellation(t *testing.T) {
	for _, mode := range []string{"stall", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			d := &repeatDriver{Driver: sim.New(nil, 4), phase: "ready", remaining: 5, stall: mode == "stall"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel" {
				d.onTap = func() {
					if len(d.order) == 3 {
						cancel()
					}
				}
			}
			e := &Engine{Recipe: repeatRecipe(), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 30}
			res, err := e.Run(ctx)
			if err == nil || res.Completed || !d.closed {
				t.Fatalf("result=%+v error=%v closed=%v", res, err, d.closed)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if mode == "stall" && !strings.Contains(err.Error(), "stop_only") {
				t.Fatal(err)
			}
			if len(d.order) != 3 {
				t.Fatalf("continued after stop: %v", d.order)
			}
		})
	}
}
