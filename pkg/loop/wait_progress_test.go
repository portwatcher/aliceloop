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

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func waitProgressEngine() (*Engine, *freshTextDriver) {
	r := menuRecipe(safetyEscalation())
	r.Escalation.NoChangeRepeats = 3
	r.Perception.ROIs["status"] = recipe.ROI{Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}
	d := &freshTextDriver{Driver: sim.New(nil, 1), blocks: func(n int) []bridge.TextBlock {
		return []bridge.TextBlock{{Text: fmt.Sprintf("Waiting page %d", 40-n), X: 20, Y: 30, W: 140, H: 20, Confidence: .99},
			{Text: fmt.Sprint(n), X: n % 2, Y: 80, W: 3, H: 2, Confidence: .3}}
	}}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation),
		Runner: &actuator.Runner{Driver: d, Realtime: true, PollInterval: time.Millisecond}}
	e.resetEscalation()
	e.configureInterrupts(nil)
	return e, d
}

func pendingWait() recipe.Step {
	return recipe.Step{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: "Ready"}, TimeoutMS: 15000}
}

func TestConditionWaitStopsOnThirdFreshUnchangedSample(t *testing.T) {
	e, d := waitProgressEngine()
	start := e.esc.stageStart
	started := time.Now()
	err := e.Runner.Step(context.Background(), pendingWait())
	if !errors.Is(err, ErrConditionNoProgress) || errors.Is(err, actuator.ErrConditionTimeout) || d.captures != 5 {
		t.Fatalf("err=%v captures=%d (three wait samples plus two safety checks)", err, d.captures)
	}
	if time.Since(started) > time.Second || !e.esc.stageStart.Equal(start) || e.esc.noChange != 0 {
		t.Fatalf("wait reused/extended stage progress: elapsed=%s escalation=%+v", time.Since(started), e.esc)
	}
}

func TestConditionWaitUntilAndSecurityPrecedeThirdSampleStop(t *testing.T) {
	for _, mode := range []string{"until", "security", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			e, d := waitProgressEngine()
			e.Runner.DuringStep = nil // exactly one capture for each wait sample
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.blocks = func(n int) []bridge.TextBlock {
				text := "Waiting page"
				if n == 3 {
					text = "Ready"
					if mode == "security" {
						text += " verify"
					}
				}
				return []bridge.TextBlock{{Text: text, X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}
			}
			if mode == "cancel" {
				d.onRead = func(n int) {
					if n == 3 {
						cancel()
					}
				}
			}
			err := e.Runner.Step(ctx, pendingWait())
			if errors.Is(err, ErrConditionNoProgress) || d.captures != 3 {
				t.Fatalf("mode=%s err=%v captures=%d", mode, err, d.captures)
			}
			switch mode {
			case "until":
				if err != nil {
					t.Fatal(err)
				}
			case "security":
				if err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") {
					t.Fatal(err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestConditionWaitNewPageResetsButDropoutAndCounterDoNot(t *testing.T) {
	for _, changed := range []bool{false, true} {
		e, d := waitProgressEngine()
		e.Runner.DuringStep = nil
		d.blocks = func(n int) []bridge.TextBlock {
			if n == 3 && !changed {
				return nil
			}
			text := fmt.Sprintf("Waiting page %d", 50-n)
			if n >= 3 && changed {
				text = fmt.Sprintf("Different destination %d", n)
			}
			return []bridge.TextBlock{{Text: text, X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}
		}
		err := e.Runner.Step(context.Background(), pendingWait())
		want := 3
		if changed {
			want = 5
		}
		if !errors.Is(err, ErrConditionNoProgress) || d.captures != want {
			t.Fatalf("changed=%t err=%v captures=%d want=%d", changed, err, d.captures, want)
		}
	}
}

func TestConditionWaitStartsNewCounterForEachWait(t *testing.T) {
	e, d := waitProgressEngine()
	e.Runner.DuringStep = nil
	d.blocks = func(n int) []bridge.TextBlock {
		text := "Waiting page"
		if n%3 == 0 {
			text = "Ready"
		}
		return []bridge.TextBlock{{Text: text, X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}
	}
	for range 2 {
		if err := e.Runner.Step(context.Background(), pendingWait()); err != nil {
			t.Fatal(err)
		}
	}
	if d.captures != 6 {
		t.Fatal(d.captures)
	}
}

func TestConditionWaitOnlyReferencedNumericReadingsDemonstrateProgress(t *testing.T) {
	e, _ := waitProgressEngine()
	e.Recipe.Perception.ROIs["count"] = recipe.ROI{Type: "ocr_number"}
	e.Recipe.Perception.ROIs["unrelated"] = recipe.ROI{Type: "ocr_number"}
	for _, related := range []bool{false, true} {
		p := &waitProgress{}
		p.begin()
		condition := *pendingWait().Until
		if related {
			condition = recipe.Condition{ROI: "count", Equals: "9"}
		}
		for n := 1; n <= 3; n++ {
			readings := map[string]string{"status": "Waiting", "count": fmt.Sprint(n), "unrelated": fmt.Sprint(n)}
			blocks := map[string][]bridge.TextBlock{"status": {{Text: "Waiting", X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}}
			err := e.observeWaitProgress(context.Background(), p, condition, image.NewRGBA(image.Rect(0, 0, 320, 180)), nil, readings, blocks)
			if related && err != nil || !related && n == 3 && !errors.Is(err, ErrConditionNoProgress) || !related && n < 3 && err != nil {
				t.Fatalf("related=%t n=%d err=%v", related, n, err)
			}
		}
	}
}

func TestConditionWaitNumericDropoutAndFormattingDoNotResetProgress(t *testing.T) {
	for _, values := range [][]string{{"1", "", "1"}, {"1", "bad 2", "1"}, {"1", "1.0", "+01.00"}} {
		e, _ := waitProgressEngine()
		e.Recipe.Perception.ROIs["count"] = recipe.ROI{Type: "ocr_number"}
		p := &waitProgress{}
		p.begin()
		for i, value := range values {
			readings := map[string]string{"status": "Waiting", "count": value}
			blocks := map[string][]bridge.TextBlock{"status": {{Text: "Waiting", X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}}
			err := e.observeWaitProgress(context.Background(), p, recipe.Condition{ROI: "count", Equals: "9"}, image.NewRGBA(image.Rect(0, 0, 320, 180)), nil, readings, blocks)
			if i == 2 && !errors.Is(err, ErrConditionNoProgress) || i < 2 && err != nil {
				t.Fatalf("values=%q sample=%d err=%v", values, i+1, err)
			}
		}
	}
}

func TestConditionWaitNoProgressStopsRunWithoutPlannerOrFollowingInput(t *testing.T) {
	r := menuRecipe(safetyEscalation())
	r.Escalation.NoChangeRepeats = 3
	r.Stages, r.Choices = r.Stages[:1], r.Choices[:1]
	r.Choices[0].Steps = []recipe.Step{pendingWait(), keyTap("F")}
	r.Choices[0].When = &recipe.Condition{ROI: "status", Contains: "ready"}
	// lowercase ready authorizes the outer choice; the wait requires an exact
	// different label so its own observations cannot satisfy it by accident.
	r.Choices[0].Steps[0].Until = &recipe.Condition{ROI: "status", Equals: "finished"}
	d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "ready" }}
	var calls int32
	e := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), Realtime: true, MaxTicks: 10}
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrConditionNoProgress) || res.Ticks != 1 || res.Completed || res.Recoveries != 0 || atomic.LoadInt32(&calls) != 0 || len(d.keys) != 0 {
		t.Fatalf("res=%+v err=%v keys=%v planner=%d", res, err, d.keys, calls)
	}
}

func TestTerminalCleanupWaitAlsoStopsAtThirdSample(t *testing.T) {
	r := terminalRecipe()
	r.Escalation.NoChangeRepeats = 3
	r.Choices[0].StopTimeoutMS = 30000
	r.Choices[0].Steps[1].TimeoutMS = 15000
	e, d := terminalEngine(r, "low ready")
	e.Realtime = true
	d.noDialog = true
	started := time.Now()
	res, err := e.Run(context.Background())
	if !errors.Is(err, ErrConditionNoProgress) || !errors.Is(err, ErrReflexStopped) || res.Completed || len(d.keys) != 1 || d.keys[0] != "ESC" || time.Since(started) > time.Second {
		t.Fatalf("res=%+v err=%v keys=%v duration=%s", res, err, d.keys, time.Since(started))
	}
}

func TestConditionWaitEvidenceUsesThirdFrameAndFreezesPNG(t *testing.T) {
	e, _ := waitProgressEngine()
	e.Bus = actor.NewBus[Event]()
	ch, stop := e.Bus.Subscribe(8)
	p := &waitProgress{}
	p.begin()
	frame := []byte{1, 2, 3}
	for n := 1; n <= 3; n++ {
		readings := map[string]string{"status": fmt.Sprintf("Waiting %d", n)}
		blocks := map[string][]bridge.TextBlock{"status": {{Text: readings["status"], X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}}
		_ = e.observeWaitProgress(context.Background(), p, *pendingWait().Until, image.NewRGBA(image.Rect(0, 0, 320, 180)), frame, readings, blocks)
		readings["status"] = "mutated"
	}
	frame[0] = 99
	stop()
	proofs := 0
	for event := range ch {
		proofs++
		if event.State.ROIReadings["status"] != "Waiting 3" || event.Frame[0] != 1 {
			t.Fatalf("stale evidence: %+v", event)
		}
	}
	if proofs != 1 {
		t.Fatal(proofs)
	}
}

func TestConditionWaitCustomObserverStillNeedsFreshProgress(t *testing.T) {
	r := menuRecipe(nil)
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3}
	d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "waiting" }}
	calls, begins := 0, 0
	runner := &actuator.Runner{Driver: d, Realtime: true, PollInterval: time.Millisecond,
		EvaluateCondition:  func(context.Context, recipe.Condition) (bool, error) { calls++; return false, nil },
		BeginConditionWait: func() { begins++ }}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: runner}
	e.resetEscalation()
	e.configureInterrupts(nil)
	runner.DuringStep = nil
	err := runner.Step(context.Background(), pendingWait())
	if !errors.Is(err, ErrConditionNoProgress) || calls != 3 || d.captures != 3 || begins != 1 {
		t.Fatalf("err=%v observer calls=%d fresh captures=%d begins=%d", err, calls, d.captures, begins)
	}
}

type waitNumericDriver struct {
	*freshTextDriver
	numericReads int
}

func (d *waitNumericDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, mode string) (string, []bridge.TextBlock, error) {
	if mode == "ocr_number" {
		d.numericReads++
		r, _, _, _ := img.At(0, 0).RGBA()
		return fmt.Sprint(int(r >> 8)), nil, nil
	}
	return d.freshTextDriver.RecognizeROI(ctx, img, rect, mode)
}

func TestConditionWaitReadsMissingNumericDependenciesOnSameFreshCapture(t *testing.T) {
	for _, custom := range []bool{false, true} {
		r := menuRecipe(nil)
		r.Escalation = &recipe.Escalation{NoChangeRepeats: 3}
		r.Perception.ROIs["status"] = recipe.ROI{Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}
		r.Perception.ROIs["count"] = recipe.ROI{Type: "ocr_number", Rect: [4]float64{0, 0, .1, .1}}
		ctx, cancel := context.WithCancel(context.Background())
		d := &waitNumericDriver{freshTextDriver: &freshTextDriver{Driver: sim.New(nil, 1), blocks: func(int) []bridge.TextBlock {
			return []bridge.TextBlock{{Text: "Waiting", X: 20, Y: 30, W: 140, H: 20, Confidence: .99}}
		}}}
		runner := &actuator.Runner{Driver: d, Realtime: true, PollInterval: time.Millisecond}
		calls := 0
		if custom {
			runner.EvaluateCondition = func(context.Context, recipe.Condition) (bool, error) { calls++; return calls == 4, nil }
		} else {
			d.onRead = func(n int) {
				if n == 4 {
					cancel()
				}
			}
		}
		e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: runner}
		e.resetEscalation()
		e.configureInterrupts(nil)
		runner.DuringStep = nil
		// The default observer short-circuits before count. Progress must still
		// read that dependency from the already captured image, not cached data.
		condition := recipe.Condition{All: []recipe.Condition{{ROI: "status", Equals: "Ready"}, {ROI: "count", Equals: "9"}}}
		err := runner.Step(ctx, recipe.Step{Action: "wait_until", Until: &condition, TimeoutMS: 1000})
		cancel()
		if errors.Is(err, ErrConditionNoProgress) || d.captures != 4 || d.numericReads != 3 || custom && err != nil || !custom && !errors.Is(err, context.Canceled) {
			t.Fatalf("custom=%t err=%v captures=%d number reads=%d", custom, err, d.captures, d.numericReads)
		}
	}
}

func TestConditionWaitNoProgressReleasesPreviouslyHeldKey(t *testing.T) {
	for _, failRelease := range []bool{false, true} {
		r := menuRecipe(safetyEscalation())
		r.Escalation.NoChangeRepeats = 3
		base := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "waiting" }}
		d := &safetyHeldDriver{screenDriver: base}
		var driver bridge.TargetDriver = d
		if failRelease {
			driver = &waitReleaseErrorDriver{safetyHeldDriver: d}
		}
		e := &Engine{Recipe: r, Driver: driver, Blackboard: blackboard.New(r.Navigation),
			Runner: &actuator.Runner{Driver: driver, Realtime: true, PollInterval: time.Millisecond}}
		e.resetEscalation()
		e.configureInterrupts(nil)
		err := e.Runner.Execute(context.Background(), recipe.Choice{ID: "bounded_hold", Steps: []recipe.Step{
			{Action: "key_down", Key: "LMB"}, pendingWait(), keyTap("F"),
		}})
		if !errors.Is(err, ErrConditionNoProgress) || d.held || d.down != 1 || d.up != 1 || len(base.keys) != 0 {
			t.Fatalf("err=%v held=%t down=%d up=%d keys=%v", err, d.held, d.down, d.up, base.keys)
		}
		if errors.Is(err, actuator.ErrInputRelease) != failRelease || failRelease && !strings.Contains(err.Error(), "fixture release failed") {
			t.Fatalf("release error was masked: %v", err)
		}
	}
}

type waitReleaseErrorDriver struct{ *safetyHeldDriver }

func (d *waitReleaseErrorDriver) KeyUp(ctx context.Context, key string) error {
	if err := d.safetyHeldDriver.KeyUp(ctx, key); err != nil {
		return err
	}
	return errors.New("fixture release failed")
}
