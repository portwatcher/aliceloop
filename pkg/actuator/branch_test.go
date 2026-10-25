package actuator

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func testBranch(selected []recipe.Step) recipe.Step {
	return recipe.Step{Action: "choose", Cases: []recipe.StepCase{
		{When: recipe.Condition{ROI: "screen", Equals: "yes"}, Steps: selected},
		{When: recipe.Condition{ROI: "screen", Equals: "no"}, Steps: []recipe.Step{{Action: "key_tap", Key: "WRONG"}}},
	}}
}

func TestChooseUsesOneExecutionOwnerAndCannotMutateRecipe(t *testing.T) {
	d := &heldDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
	steps := []recipe.Step{{Action: "key_down", Key: "W"}, testBranch([]recipe.Step{{Action: "key_up", Key: "W"}, {Action: "key_tap", Key: "F"}})}
	choice := recipe.Choice{ID: "branch", Steps: steps}
	before := append([]recipe.Step(nil), steps...)
	checks := 0
	r := Runner{Driver: d, ChooseCase: func(context.Context, []recipe.StepCase) (int, error) {
		if !d.held["W"] {
			t.Fatal("parent held input lost at branch boundary")
		}
		return 0, nil
	}, BeforeStep: func(context.Context, int, recipe.Step) error { checks++; return nil }}
	if err := r.Execute(context.Background(), choice); err != nil || len(d.held) != 0 || d.taps != 1 || checks < 3 {
		t.Fatalf("err=%v held=%v taps=%d checks=%d", err, d.held, d.taps, checks)
	}
	if !reflect.DeepEqual(before, choice.Steps) {
		t.Fatal("execution modified recipe source")
	}
}

func TestChooseErrorsCancelAndDeadlineReleaseParentAndBranchKeys(t *testing.T) {
	for _, mode := range []string{"error", "invalid", "cancel", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			d := &heldDriver{Driver: sim.New(nil, 4), held: map[string]bool{}}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			stop := errors.New("no current case")
			r := Runner{Driver: d, Realtime: true, ChooseCase: func(context.Context, []recipe.StepCase) (int, error) {
				switch mode {
				case "error":
					return -1, stop
				case "invalid":
					return 99, nil
				case "cancel":
					cancel()
				}
				return 0, nil
			}}
			branch := testBranch([]recipe.Step{{Action: "key_down", Key: "A"}, {Action: "wait", DurationMS: 200, Timing: "exact"}, {Action: "key_tap", Key: "F"}})
			err := r.Execute(ctx, recipe.Choice{ID: "parent", Steps: []recipe.Step{{Action: "key_down", Key: "W"}, branch, {Action: "key_tap", Key: "E"}}})
			if err == nil || len(d.held) != 0 || d.taps != 0 {
				t.Fatalf("err=%v held=%v taps=%d", err, d.held, d.taps)
			}
			if mode == "error" && !errors.Is(err, stop) {
				t.Fatal(err)
			}
			if mode == "deadline" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		})
	}
}

func TestRequiredTextNeverFallsBackToUnguardedLocator(t *testing.T) {
	d := sim.New(nil, 1)
	r := Runner{Driver: d}
	step := recipe.Step{Action: "tap_text", Text: "Confirm", Require: &recipe.Condition{ROI: "screen", Contains: "Dialog"}}
	if err := r.Step(context.Background(), step); err == nil || len(d.Taps()) != 0 {
		t.Fatalf("err=%v taps=%v", err, d.Taps())
	}
}
