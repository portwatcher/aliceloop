package loop

import (
	"context"
	"errors"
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

func deadlineRecipe(ms int) *recipe.Recipe {
	r := menuRecipe(&recipe.Escalation{StageTimeoutMS: ms})
	r.Perception.TickIntervalMS = 1
	r.Stages = r.Stages[:1]
	r.Choices = r.Choices[:1]
	r.Choices[0].Steps = []recipe.Step{{Action: "key_hold", Key: "LMB", DurationMS: 1000, Timing: "exact"}, keyTap("F")}
	return r
}

func TestStageDeadlineCancelsLongMacroAndReleasesKey(t *testing.T) {
	r := deadlineRecipe(80)
	base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "ready" }}
	d := &safetyHeldDriver{screenDriver: base}
	var calls int32
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), Realtime: true, MaxTicks: 1}
	started := time.Now()
	res, err := e.Run(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "stage menu") || res.Completed || res.Recoveries != 0 || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("result=%+v err=%v planner calls=%d", res, err, calls)
	}
	if d.held || d.down != 1 || d.up != 1 || len(base.keys) != 0 || time.Since(started) > 800*time.Millisecond {
		t.Fatalf("late/unreleased hold: held=%t down=%d up=%d keys=%v elapsed=%s", d.held, d.down, d.up, base.keys, time.Since(started))
	}
}

type deadlineCaptureDriver struct {
	bridge.TargetDriver
	base       *screenDriver
	ignore     bool
	closed     bool
	captureCtx context.Context
}

func (d *deadlineCaptureDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	d.captureCtx = ctx
	if d.ignore {
		time.Sleep(120 * time.Millisecond)
		return d.base.Screencap(context.Background())
	}
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func (d *deadlineCaptureDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, mode string) (string, []bridge.TextBlock, error) {
	return d.base.RecognizeROI(ctx, img, rect, mode)
}

func (d *deadlineCaptureDriver) Close() error { d.closed = true; return d.TargetDriver.Close() }

func TestStageDeadlineIncludesCaptureAndRejectsLateSuccess(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		r := deadlineRecipe(60)
		base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "done" }}
		d := &deadlineCaptureDriver{TargetDriver: base, base: base, ignore: ignore}
		ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 1}).Run(ctx)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "stage menu") || res.Completed || res.StagesCompleted != 0 || len(base.keys) != 0 || !d.closed {
			t.Fatalf("ignore=%t result=%+v err=%v keys=%v closed=%t", ignore, res, err, base.keys, d.closed)
		}
	}
}

type deadlineMapDriver struct {
	bridge.TargetDriver
	opened bool
}

func (d *deadlineMapDriver) KeyTap(ctx context.Context, key string) error {
	if key == "M" {
		d.opened = true
		<-ctx.Done()
		return ctx.Err()
	}
	return d.TargetDriver.KeyTap(ctx, key)
}

func TestStageDeadlineIncludesNavigationMacro(t *testing.T) {
	r := MapWalkRecipe()
	r.Escalation = &recipe.Escalation{StageTimeoutMS: 300}
	w, templates := NewMapWalkWorld()
	d := &deadlineMapDriver{TargetDriver: w}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, err := (&Engine{Recipe: r, Driver: d, Templates: templates, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 1}).Run(ctx)
	if !d.opened || !errors.Is(err, ErrStageDeadline) || res.Completed || res.Recoveries != 0 {
		t.Fatalf("opened=%t result=%+v err=%v", d.opened, res, err)
	}
}

func TestStageDeadlineReusesClockAndRenewsOnlyForStageOrRepeat(t *testing.T) {
	r := repeatRecipe()
	r.Escalation.StageTimeoutMS = 1000
	e := &Engine{Recipe: r, Realtime: true}
	e.resetEscalation()
	first, c1 := e.stageContext(context.Background())
	defer c1()
	want, _ := first.Deadline()
	// Recreating a tick must retain the original deadline even if its most
	// recent observation changes, or no change detection has reset its count.
	e.worldObservedAt = time.Now().Add(time.Hour)
	e.esc.noChange = 0
	again, c2 := e.stageContext(context.Background())
	defer c2()
	got, _ := again.Deadline()
	if !got.Equal(want) {
		t.Fatalf("ordinary tick extended deadline: %s -> %s", want, got)
	}
	// Make the old stage expired without sleeping. Advancing to the next
	// stage must create its own clock, not retain the expired one.
	e.esc.stageStart = time.Now().Add(-time.Second)
	e.stageIndex = 1
	next, c3 := e.stageContext(context.Background())
	defer c3()
	nextEnd, _ := next.Deadline()
	if time.Until(nextEnd) < 900*time.Millisecond || e.esc.stageKey != "work" {
		t.Fatalf("next stage retained old clock: key=%s remaining=%s", e.esc.stageKey, time.Until(nextEnd))
	}
	// advanceStage clears stageKey at a bounded group's back edge.
	e.esc.stageStart = time.Now().Add(-time.Second)
	e.stageIndex, e.esc.stageKey = 0, ""
	repeat, c4 := e.stageContext(context.Background())
	defer c4()
	repeatEnd, _ := repeat.Deadline()
	if time.Until(repeatEnd) < 900*time.Millisecond || e.esc.stageKey != "start" {
		t.Fatalf("repeat retained old clock: key=%s remaining=%s", e.esc.stageKey, time.Until(repeatEnd))
	}
}

func TestStageDeadlineDisabledAndVirtualClockStayUnchanged(t *testing.T) {
	for _, real := range []bool{false, true} {
		r := deadlineRecipe(0)
		if !real {
			r.Escalation.StageTimeoutMS = 1000
		}
		e := &Engine{Recipe: r, Realtime: real}
		e.resetEscalation()
		parent := context.Background()
		ctx, cancel := e.stageContext(parent)
		cancel()
		if ctx != parent || ctx.Err() != nil {
			t.Fatalf("real=%t disabled wall clock changed parent", real)
		}
	}
}

func TestStageDeadlineCannotBecomeRecoveryAndKeepsParentCancellation(t *testing.T) {
	e := &Engine{Recipe: deadlineRecipe(100), Realtime: true}
	e.resetEscalation()
	ctx, cancel := e.stageContext(context.Background())
	defer cancel()
	// Check wall time independently of context timer callback scheduling.
	e.esc.stageStart = time.Now().Add(-time.Second)
	var calls int32
	e.Planner = plannerStub(t, &calls)
	if _, err := e.escalate(ctx, "stage too slow", false, "", nil, blackboard.WorldState{}, 0); !errors.Is(err, ErrStageDeadline) || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("deadline escalated: err=%v planner=%d", err, calls)
	}
	parent, stop := context.WithCancel(context.Background())
	stop()
	if err := e.stageContextError(parent); !errors.Is(err, context.Canceled) || errors.Is(err, ErrStageDeadline) {
		t.Fatalf("external cancellation was replaced: %v", err)
	}
}

type deadlineReleaseFailureDriver struct {
	*safetyHeldDriver
	releaseErr, closeErr error
	releaseContextOK     bool
}

func (d *deadlineReleaseFailureDriver) KeyUp(ctx context.Context, key string) error {
	d.releaseContextOK = ctx.Err() == nil
	_ = d.safetyHeldDriver.KeyUp(ctx, key)
	return d.releaseErr
}

func (d *deadlineReleaseFailureDriver) Close() error { return d.closeErr }

func TestStageDeadlinePreservesReleaseAndCloseFailures(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		r := deadlineRecipe(60)
		if explicit {
			r.Choices[0].Steps = []recipe.Step{{Action: "key_down", Key: "LMB"}, {Action: "wait", DurationMS: 1000, Timing: "exact"}, keyTap("F")}
		}
		base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "ready" }}
		d := &deadlineReleaseFailureDriver{safetyHeldDriver: &safetyHeldDriver{screenDriver: base}, releaseErr: errors.New("release failed"), closeErr: errors.New("close failed")}
		res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 1}).Run(context.Background())
		if !errors.Is(err, ErrStageDeadline) || !errors.Is(err, d.releaseErr) || !errors.Is(err, d.closeErr) || !d.releaseContextOK || d.up != 1 || res.Completed || len(base.keys) != 0 {
			t.Fatalf("explicit=%t result=%+v err=%v releaseCtx=%t up=%d keys=%v", explicit, res, err, d.releaseContextOK, d.up, base.keys)
		}
	}
}

func TestReleaseFailureCannotBeSwallowedByObservedCompletion(t *testing.T) {
	r := deadlineRecipe(1000)
	base := &screenDriver{Driver: sim.New(nil, 1)}
	d := &deadlineReleaseFailureDriver{safetyHeldDriver: &safetyHeldDriver{screenDriver: base}, releaseErr: errors.New("release failed")}
	base.status = func() string {
		if d.held {
			return "done"
		}
		return "ready"
	}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 4}).Run(context.Background())
	if !errors.Is(err, actuator.ErrInputRelease) || !errors.Is(err, d.releaseErr) || res.Completed || res.Ticks != 1 || d.up != 1 || len(base.keys) != 0 {
		t.Fatalf("result=%+v err=%v up=%d keys=%v", res, err, d.up, base.keys)
	}
}

func TestReflexReleaseFailureCannotBecomeOrdinaryWaitTimeout(t *testing.T) {
	base := &screenDriver{Driver: sim.New(nil, 1)}
	d := &deadlineReleaseFailureDriver{safetyHeldDriver: &safetyHeldDriver{screenDriver: base}, releaseErr: errors.New("release failed")}
	r := deadlineRecipe(0)
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation)}
	e.Runner = &actuator.Runner{Driver: d, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) { return false, nil }}
	e.pendingReflex = &recipe.Choice{ID: "conditional_hold", Steps: []recipe.Step{
		{Action: "key_down", Key: "LMB"},
		{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Equals: "ready"}, TimeoutMS: 10},
		keyTap("F"),
	}}
	done, err := e.runPendingReflex(context.Background(), blackboard.WorldState{}, nil)
	if done || !errors.Is(err, actuator.ErrConditionTimeout) || !errors.Is(err, actuator.ErrInputRelease) || d.up != 1 || len(base.keys) != 0 {
		t.Fatalf("done=%t err=%v up=%d keys=%v", done, err, d.up, base.keys)
	}
}
