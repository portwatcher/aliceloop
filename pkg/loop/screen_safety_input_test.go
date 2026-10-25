package loop

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type safetyMapDriver struct {
	*sim.MapWorld
	captures, hazardAt int
	keys               []string
}

var safetyMapRect = [4]float64{.01, .01, .9, .01}

func (d *safetyMapDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	d.captures++
	return d.MapWorld.Screencap(ctx)
}
func (d *safetyMapDriver) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if rect == safetyMapRect {
		if d.captures >= d.hazardAt {
			return "verify", nil, nil
		}
		return "", nil, nil
	}
	return d.MapWorld.RecognizeROI(ctx, img, rect, kind)
}
func (d *safetyMapDriver) KeyTap(ctx context.Context, key string) error {
	d.keys = append(d.keys, key)
	return d.MapWorld.KeyTap(ctx, key)
}

func TestScreenSafetyBeforeMapInputAndMapClose(t *testing.T) {
	for _, hazardAt := range []int{1, 2, 3} {
		t.Run(string(rune('0'+hazardAt)), func(t *testing.T) {
			r := MapWalkRecipe()
			r.Navigation.Map.Open = []recipe.Step{keyTap("M")}
			r.Perception.ROIs["status"] = recipe.ROI{Type: "ocr_text", Rect: safetyMapRect}
			r.Escalation = safetyEscalation()
			w, templates := NewMapWalkWorld()
			d := &safetyMapDriver{MapWorld: w, hazardAt: hazardAt}
			e := &Engine{Recipe: r, Driver: d, Templates: templates, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}
			res, err := e.Run(context.Background())
			wantKeys := ""
			if hazardAt > 1 {
				wantKeys = "M"
			}
			if err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") || res.Completed || strings.Join(d.keys, ",") != wantKeys {
				t.Fatalf("result=%+v err=%v keys=%v", res, err, d.keys)
			}
		})
	}
}

type safetyHeldDriver struct {
	*screenDriver
	held     bool
	down, up int
}

func (d *safetyHeldDriver) KeyDown(context.Context, string) error {
	d.held = true
	d.down++
	return nil
}
func (d *safetyHeldDriver) KeyUp(context.Context, string) error { d.held = false; d.up++; return nil }

func TestScreenSafetyReleasesHeldKeyWithoutFollowupInput(t *testing.T) {
	e, base := safetyInterruptEngine(t)
	d := &safetyHeldDriver{screenDriver: base}
	base.status = func() string {
		if d.held {
			return "verify"
		}
		return "ready"
	}
	e.Driver, e.Runner.Driver = d, d
	e.Runner.Realtime, e.Runner.PollInterval = true, time.Millisecond
	err := e.Runner.Execute(context.Background(), recipe.Choice{ID: "hold", Steps: []recipe.Step{
		{Action: "key_hold", Key: "LMB", DurationMS: 50, Timing: "exact"}, {Action: "key_tap", Key: "F"},
	}})
	if err == nil || !strings.Contains(err.Error(), "user action required") || d.held || d.down != 1 || d.up != 1 || len(base.keys) != 0 {
		t.Fatalf("err=%v held=%t downs=%d ups=%d keys=%v", err, d.held, d.down, d.up, base.keys)
	}
}

func TestScreenSafetyComposesCustomHooksAndChecksLegacyPrompt(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		r := menuRecipe(safetyEscalation())
		r.Stages = nil
		if legacy {
			r.Escalation = nil
			r.Perception.ROIs = map[string]recipe.ROI{"center_prompt": {Type: "ocr_text", Rect: [4]float64{0, 0, 1, 1}}}
		}
		d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "verify captcha" }}
		customCalls := 0
		runner := &actuator.Runner{Driver: d, BeforeStep: func(context.Context, int, recipe.Step) error { customCalls++; return nil }, DuringStep: func(context.Context) error { customCalls++; return nil }}
		e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: runner}
		e.configureInterrupts(nil)
		for _, err := range []error{runner.BeforeStep(context.Background(), 1, keyTap("F")), runner.DuringStep(context.Background())} {
			if err == nil || !strings.Contains(err.Error(), "user action required") {
				t.Fatalf("legacy=%t err=%v", legacy, err)
			}
		}
		if customCalls != 0 || len(d.keys) != 0 {
			t.Fatalf("customCalls=%d keys=%v", customCalls, d.keys)
		}
	}
}

func TestScreenSafetyAbsentDoesNotInventAnomaly(t *testing.T) {
	e, d := safetyInterruptEngine(t)
	d.status = func() string { return "ready" }
	if err := e.Runner.Execute(context.Background(), recipe.Choice{ID: "macro", Steps: []recipe.Step{keyTap("A"), keyTap("B")}}); err != nil || strings.Join(d.keys, ",") != "A,B" {
		t.Fatalf("err=%v keys=%v", err, d.keys)
	}
}

func TestScreenSafetyStopOnlyDoesNotWaitForAnotherFrame(t *testing.T) {
	e, d := safetyInterruptEngine(t)
	e.Recipe.Escalation.StopOnly = true
	e.Recipe.Escalation.Anomalies[0].NeedsUser = false
	e.resetEscalation()
	err := e.Runner.BeforeStep(context.Background(), 1, keyTap("F"))
	if err == nil || !strings.Contains(err.Error(), "stopped without recovery (stop_only): anomaly verification") || d.captures != 1 || len(d.keys) != 0 {
		t.Fatalf("err=%v captures=%d keys=%v", err, d.captures, d.keys)
	}
}

func TestScreenSafetyChecksSuccessfulCustomConditionBeforeInput(t *testing.T) {
	r := menuRecipe(safetyEscalation())
	d := &screenDriver{Driver: sim.New(nil, 1), status: func() string { return "verify" }}
	runner := &actuator.Runner{Driver: d, EvaluateCondition: func(context.Context, recipe.Condition) (bool, error) { return true, nil }}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: runner}
	e.configureInterrupts(nil)
	err := runner.Execute(context.Background(), recipe.Choice{ID: "wait_then_input", Steps: []recipe.Step{
		{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: "done"}, TimeoutMS: 100}, keyTap("F"),
	}})
	if err == nil || !strings.Contains(err.Error(), "user action required: anomaly verification") || len(d.keys) != 0 {
		t.Fatalf("err=%v keys=%v", err, d.keys)
	}
}

type safetyTextDriver struct{ *screenDriver }

func (d *safetyTextDriver) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return "ready", []bridge.TextBlock{{Text: "ready", X: 77, Y: 8, W: 30, H: 10}}, nil
}

func TestScreenSafetyPreservesFreshConditionTextBlocks(t *testing.T) {
	r := menuRecipe(nil)
	r.Perception.ROIs["center_prompt"] = r.Perception.ROIs["status"]
	d := &safetyTextDriver{screenDriver: &screenDriver{Driver: sim.New(nil, 1)}}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{Driver: d}}
	e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"center_prompt": {{Text: "ready", X: 1, W: 30, H: 10}}})
	e.configureInterrupts(nil)
	matched, err := e.Runner.EvaluateCondition(context.Background(), recipe.Condition{ROI: "center_prompt", Contains: "ready"})
	b, ok := e.Blackboard.FindTextBlock("ready", "center_prompt")
	if err != nil || !matched || !ok || b.X != 77 {
		t.Fatalf("matched=%t err=%v fresh block=%+v present=%t", matched, err, b, ok)
	}
}
