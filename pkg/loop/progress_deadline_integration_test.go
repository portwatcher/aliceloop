package loop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestProgressDeadlineCancelsHeldInputAndPreservesReleaseErrors(t *testing.T) {
	for _, failure := range []bool{false, true} {
		r := deadlineRecipe(1000)
		r.Escalation.ProgressTimeoutMS = 70
		base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "ready" }}
		d := &deadlineReleaseFailureDriver{safetyHeldDriver: &safetyHeldDriver{screenDriver: base}}
		if failure {
			d.releaseErr, d.closeErr = errors.New("release failed"), errors.New("close failed")
		}
		var calls int32
		e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), Realtime: true, MaxTicks: 1}
		started := time.Now()
		res, err := e.Run(context.Background())
		if !errors.Is(err, ErrProgressDeadline) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrStageDeadline) || res.Completed || res.Recoveries != 0 || atomic.LoadInt32(&calls) != 0 {
			t.Fatalf("failure=%t result=%+v err=%v planner=%d", failure, res, err, calls)
		}
		if d.held || d.down != 1 || d.up != 1 || !d.releaseContextOK || len(base.keys) != 0 || time.Since(started) > 800*time.Millisecond {
			t.Fatalf("held=%t down/up=%d/%d releaseCtx=%t keys=%v", d.held, d.down, d.up, d.releaseContextOK, base.keys)
		}
		if failure && (!errors.Is(err, actuator.ErrInputRelease) || !errors.Is(err, d.releaseErr) || !errors.Is(err, d.closeErr)) {
			t.Fatalf("lost cleanup errors: %v", err)
		}
	}
}

func TestProgressDeadlineCancelsCaptureAndRejectsLateCompletion(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		r := deadlineRecipe(1000)
		r.Escalation.ProgressTimeoutMS = 60
		base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "done" }}
		d := &deadlineCaptureDriver{TargetDriver: base, base: base, ignore: ignore}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 1}).Run(context.Background())
		if !errors.Is(err, ErrProgressDeadline) || res.Completed || res.StagesCompleted != 0 || len(base.keys) != 0 || !d.closed {
			t.Fatalf("ignore=%t result=%+v err=%v keys=%v closed=%t", ignore, res, err, base.keys, d.closed)
		}
	}
}

func TestProgressDeadlineIncludesNavigationMacro(t *testing.T) {
	r := MapWalkRecipe()
	r.Escalation = &recipe.Escalation{StageTimeoutMS: 5000, ProgressTimeoutMS: 300}
	w, templates := NewMapWalkWorld()
	d := &deadlineMapDriver{TargetDriver: w}
	res, err := (&Engine{Recipe: r, Driver: d, Templates: templates, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 1}).Run(context.Background())
	if !d.opened || !errors.Is(err, ErrProgressDeadline) || errors.Is(err, ErrStageDeadline) || res.Completed || res.Recoveries != 0 {
		t.Fatalf("opened=%t result=%+v err=%v", d.opened, res, err)
	}
}

type distanceClockDriver struct {
	bridge.TargetDriver
	x, taps, attempts int
}

func (d *distanceClockDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if err := bridge.Wait(ctx, 20*time.Millisecond); err != nil {
		return nil, nil, err
	}
	return image.NewRGBA(image.Rect(0, 0, 32, 32)), nil, nil
}

func (d *distanceClockDriver) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return fmt.Sprintf("(%d,0,0)", d.x), nil, nil
}

func (d *distanceClockDriver) KeyTap(ctx context.Context, key string) error {
	d.attempts++
	if err := bridge.Wait(ctx, 200*time.Millisecond); err != nil {
		return err
	}
	d.x += 5
	d.taps++
	return nil
}

func distanceClockRecipe(absolute int) *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "observed_approach", Target: recipe.Target{Driver: "sim"},
		Perception: recipe.Perception{TickIntervalMS: 1, ROIs: map[string]recipe.ROI{"coords": {Type: "ocr_coords", Rect: [4]float64{0, 0, 1, 1}}}},
		Navigation: recipe.Navigation{Localizer: recipe.LocalizerHUDCoords, ArrivalRadius: 1, StuckThresholdDist: 1, Waypoints: []recipe.Waypoint{{ID: "goal", X: 1000}}},
		Escalation: &recipe.Escalation{StageTimeoutMS: absolute, ProgressTimeoutMS: 300, NoChangeRepeats: 3},
		Choices:    []recipe.Choice{{ID: "move_forward_probe", Moves: true, Steps: []recipe.Step{{Action: "key_tap", Key: "W"}}}},
	}
	r.Defaults()
	return r
}

func TestProgressRenewsCurrentTickContextWithoutExtendingAbsoluteLimit(t *testing.T) {
	for _, absolute := range []int{1000, 380} {
		d := &distanceClockDriver{TargetDriver: sim.New(nil, 1)}
		e := &Engine{Recipe: distanceClockRecipe(absolute), Driver: d, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 2}
		res, err := e.Run(context.Background())
		if absolute == 1000 {
			// First baseline near 20ms; next distance improves near 240ms.
			// The second 200ms input crosses the OLD 300ms deadline and must
			// finish under the new one, proving the actual engine ctx changed.
			if !errors.Is(err, ErrTickLimit) || res.Ticks != 2 || d.taps != 2 || !e.esc.progress.at.After(e.esc.stageStart) {
				t.Fatalf("renewed tick result=%+v err=%v taps=%d", res, err, d.taps)
			}
		} else if !errors.Is(err, ErrStageDeadline) || errors.Is(err, ErrProgressDeadline) || d.taps != 1 || d.attempts != 2 || res.Completed {
			t.Fatalf("absolute cap result=%+v err=%v taps=%d attempts=%d", res, err, d.taps, d.attempts)
		}
	}
}

func TestProgressDeadlineCannotRequestRecoveryOrHideParentCancellation(t *testing.T) {
	e, start := progressClockEngine()
	e.tickTime = start.Add(120 * time.Second)
	var calls int32
	e.Planner = plannerStub(t, &calls)
	if _, err := e.escalate(context.Background(), "stalled", false, "", nil, blackboard.WorldState{}, 0); !errors.Is(err, ErrProgressDeadline) || calls != 0 {
		t.Fatalf("requested recovery: %v calls=%d", err, calls)
	}
	e.Realtime = true
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.observeGoalProgress(ctx, time.Now()); !errors.Is(err, context.Canceled) || errors.Is(err, ErrProgressDeadline) {
		t.Fatalf("lost parent cancellation: %v", err)
	}
}

func TestProgressTimeoutDoesNotWeakenThreeUnchangedObservations(t *testing.T) {
	e, start := progressClockEngine()
	readings := map[string]string{"screen": "unchanged"}
	for i := 0; i <= 3; i++ {
		at := start.Add(time.Duration(i+1) * time.Second)
		setProgressFix(e, at, 100)
		if _, err := e.observeGoalProgress(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		problem, _ := e.detectProblem(blackboard.WorldState{ROIReadings: readings}, readings, at, 0, nil)
		if i == 3 && !strings.Contains(problem, "no observable change after 3") {
			t.Fatalf("lost 3same bound: %q", problem)
		}
		if i < 3 && problem != "" {
			t.Fatalf("early stop: %s", problem)
		}
		e.noteExecuted(recipe.Choice{ID: "move_forward_probe", Moves: true}, true)
	}
}
