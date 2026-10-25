package loop

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func pageCondition(words ...string) recipe.Condition {
	var c recipe.Condition
	for _, word := range words {
		c.All = append(c.All, recipe.Condition{ROI: "status", Contains: word})
	}
	return c
}

func branchCases() []recipe.StepCase {
	confirm, failed := pageCondition("Dialog", "Confirm", "Cancel"), pageCondition("Failed", "Exit")
	exit := recipe.Step{Action: "tap_text", Text: "Exit", ROI: "status", Require: &failed}
	return []recipe.StepCase{
		{When: confirm, Steps: []recipe.Step{
			{Action: "tap_text", Text: "Confirm", ROI: "status", Require: &confirm},
			{Action: "wait_until", Until: &failed, TimeoutMS: 100}, exit,
		}},
		{When: failed, Steps: []recipe.Step{exit}},
	}
}

type cleanupBranchDriver struct {
	*freshTextDriver
	phase         string
	directFailure bool
	keys          []string
}

func (d *cleanupBranchDriver) KeyTap(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.keys = append(d.keys, key)
	if key == "ESC" {
		d.phase = "Dialog Confirm Cancel"
		if d.directFailure {
			d.phase = "Failed Exit"
		}
	}
	return nil
}

func (d *cleanupBranchDriver) Tap(ctx context.Context, x, y int) error {
	if err := d.freshTextDriver.Tap(ctx, x, y); err != nil {
		return err
	}
	if strings.Contains(d.phase, "Confirm") {
		d.phase = "Failed Exit"
	} else {
		d.phase = "Outside"
	}
	return nil
}

func TestTerminalChooseHandlesConfirmOrDirectFailureWithoutReturningToAttack(t *testing.T) {
	for _, direct := range []bool{false, true} {
		r := terminalRecipe()
		r.Stages = nil
		r.Perception.ROIs["status"] = recipe.ROI{Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}
		cases := branchCases()
		transition := recipe.Condition{Any: []recipe.Condition{cases[0].When, cases[1].When}}
		r.Choices = []recipe.Choice{
			{ID: "cleanup", Reflex: true, StopAfter: true, StopTimeoutMS: 1000, When: &recipe.Condition{ROI: "status", Contains: "Danger"}, Steps: []recipe.Step{
				{Action: "key_tap", Key: "ESC"},
				{Action: "wait_until", Until: &transition, TimeoutMS: 100},
				{Action: "choose", Cases: cases},
				{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Equals: "Outside"}, TimeoutMS: 100},
			}},
			{ID: "attack", Steps: []recipe.Step{{Action: "key_tap", Key: "E"}}},
		}
		d := &cleanupBranchDriver{freshTextDriver: &freshTextDriver{Driver: sim.New(nil, 1)}, phase: "Danger", directFailure: direct}
		d.blocks = func(int) []bridge.TextBlock {
			return []bridge.TextBlock{{Text: d.phase, X: 80, Y: 60, W: 200, H: 30}}
		}
		e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 4}
		res, err := e.Run(context.Background())
		wantTaps := 2
		if direct {
			wantTaps = 1
		}
		if !errors.Is(err, ErrReflexStopped) || res.Completed || d.phase != "Outside" || len(d.taps) != wantTaps || len(d.keys) != 1 || d.keys[0] != "ESC" {
			t.Fatalf("direct=%v result=%+v err=%v phase=%q taps=%v keys=%v", direct, res, err, d.phase, d.taps, d.keys)
		}
	}
}

func TestChooseOneFreshFrameRejectsUnknownMissingAmbiguousAndSecurity(t *testing.T) {
	for _, page := range []string{"Dialog Confirm Cancel", "Failed Exit", "Unknown", "", "Dialog Confirm Cancel Failed Exit", "Failed Exit verify"} {
		e, d := freshTextEngine(func(int) []bridge.TextBlock {
			if page == "" {
				return nil
			}
			return []bridge.TextBlock{{Text: page, X: 20, Y: 20, W: 280, H: 30}}
		})
		e.Blackboard = blackboard.New(e.Recipe.Navigation)
		e.Runner = &actuator.Runner{Driver: d}
		reads := 0
		d.onRead = func(int) { reads++ }
		index, err := e.chooseCase(context.Background(), branchCases())
		want := -1
		if page == "Dialog Confirm Cancel" {
			want = 0
		}
		if page == "Failed Exit" {
			want = 1
		}
		if (want >= 0) != (err == nil) || index != want || d.captures != 1 || reads != 1 || len(d.taps) != 0 {
			t.Fatalf("page=%q index=%d want=%d err=%v captures=%d reads=%d taps=%v", page, index, want, err, d.captures, reads, d.taps)
		}
	}
}

func TestTapTextRequireRejectsDifferentPageWithSameUniqueButton(t *testing.T) {
	for _, page := range []string{"Dialog Confirm Cancel", "Purchase Confirm", "Dialog Confirm Cancel verify"} {
		e, d := freshTextEngine(func(frame int) []bridge.TextBlock {
			text := "Dialog Confirm Cancel"
			if frame >= 5 {
				text = page
			}
			return []bridge.TextBlock{{Text: text, X: 20, Y: 60, W: 280, H: 30}}
		})
		require := pageCondition("Dialog", "Confirm", "Cancel")
		e.Recipe.Choices[0].Steps[1].Require = &require
		res, err := e.Run(context.Background())
		want := 0
		if page == "Dialog Confirm Cancel" {
			want = 1
		}
		if !errors.Is(err, ErrReflexStopped) || res.Completed || len(d.taps) != want {
			t.Fatalf("page=%q result=%+v err=%v taps=%v", page, res, err, d.taps)
		}
		if page == "Purchase Confirm" && !strings.Contains(err.Error(), "require is false") {
			t.Fatal(err)
		}
	}
}

func TestChooseCancellationCannotAuthorizeSelectedCase(t *testing.T) {
	e, d := freshTextEngine(func(int) []bridge.TextBlock {
		return []bridge.TextBlock{{Text: "Failed Exit", X: 20, Y: 20, W: 200, H: 30}}
	})
	e.Blackboard = blackboard.New(e.Recipe.Navigation)
	ctx, cancel := context.WithCancel(context.Background())
	d.onRead = func(int) { cancel() }
	if _, err := e.chooseCase(ctx, branchCases()); !errors.Is(err, context.Canceled) || len(d.taps) != 0 {
		t.Fatalf("err=%v taps=%v", err, d.taps)
	}
}

func TestRequiredTextUsesOneFrameForGuardAndButton(t *testing.T) {
	e, d := freshTextEngine(func(frame int) []bridge.TextBlock {
		if frame != 1 {
			t.Fatal("require caused a second capture")
		}
		return []bridge.TextBlock{{Text: "Dialog Cancel", X: 10, Y: 10, W: 150, H: 20}, textConfirm(200)}
	})
	e.Blackboard = blackboard.New(e.Recipe.Navigation)
	require := pageCondition("Dialog", "Cancel", "Confirm")
	b, err := e.locateRequiredText(context.Background(), "Confirm", "status", &require)
	if err != nil || d.captures != 1 || !image.Pt(b.X, b.Y).In(image.Rect(200, 60, 260, 90)) {
		t.Fatalf("box=%+v err=%v captures=%d", b, err, d.captures)
	}
}
