package loop

import (
	"context"
	"errors"
	"image"
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func currentNumericComparison() recipe.Condition {
	return recipe.Condition{Compare: &recipe.NumericCompare{LeftROI: "owned", RightROI: "required", Op: "gte"}}
}

func TestLiveNumericCompareReadsBothOperandsAndPropagatesErrors(t *testing.T) {
	for _, fail := range []string{"", "owned", "required"} {
		readings := map[string]string{"owned": "999", "required": "0"} // stale data must be overwritten
		var calls []string
		ocrErr := errors.New("recognition failed")
		matched, err := matchLiveCondition(currentNumericComparison(), readings, "", func(name string) (string, error) {
			calls = append(calls, name)
			if name == fail {
				return "", ocrErr
			}
			return map[string]string{"owned": "2", "required": "5"}[name], nil
		})
		want := []string{"owned", "required"}
		if fail == "owned" {
			want = want[:1]
		}
		if matched || (fail != "" && !errors.Is(err, ocrErr)) || (fail == "" && err != nil) || !reflect.DeepEqual(calls, want) {
			t.Fatalf("failed=%q matched=%t err=%v calls=%v", fail, matched, err, calls)
		}
	}
	c := recipe.Condition{All: []recipe.Condition{{ROI: "present", NotEmpty: true}, currentNumericComparison()}}
	matched, err := matchLiveCondition(c, map[string]string{}, "", func(name string) (string, error) {
		if name != "present" {
			t.Fatalf("comparison OCR ran after a missing prerequisite: %s", name)
		}
		return "", nil
	})
	if err != nil || matched {
		t.Fatalf("lazy guard result=%t err=%v", matched, err)
	}
}

type numericFrameDriver struct {
	*sim.Driver
	captures int
	frames   []image.Image
}

func (d *numericFrameDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	d.captures++
	return d.Driver.Screencap(ctx)
}

func (d *numericFrameDriver) RecognizeROI(_ context.Context, frame image.Image, rect [4]float64, _ string) (string, []bridge.TextBlock, error) {
	d.frames = append(d.frames, frame)
	if rect[0] > 0 {
		return "5", nil, nil
	}
	if d.captures == 1 {
		return "8", nil, nil
	}
	return "2", nil, nil
}

func TestNumericCompareWaitObservationUsesOneFreshFrame(t *testing.T) {
	d := &numericFrameDriver{Driver: sim.New(nil, 1)}
	if err := d.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	r := &recipe.Recipe{Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"owned": {Rect: [4]float64{0, 0, .5, 1}, Type: "ocr_number"}, "required": {Rect: [4]float64{.5, 0, .5, 1}, Type: "ocr_number"},
	}}}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{Driver: d}}
	e.Blackboard.Observe(map[string]string{"owned": "999", "required": "0"}, time.Now())
	e.configureInterrupts(nil)
	step := recipe.Step{Action: "wait_until", Until: ptrCondition(currentNumericComparison()), TimeoutMS: 1000}
	if err := e.Runner.Step(context.Background(), step); err != nil {
		t.Fatalf("first fresh comparison failed: %v", err)
	}
	if err := e.Runner.Step(context.Background(), step); !errors.Is(err, actuator.ErrConditionTimeout) {
		t.Fatalf("stale high balance reused on next frame: %v", err)
	}
	if d.captures != 2 || len(d.frames) != 4 || d.frames[0] != d.frames[1] || d.frames[2] != d.frames[3] {
		t.Fatalf("comparison mixed captures: captures=%d recognized=%d", d.captures, len(d.frames))
	}
}

func ptrCondition(c recipe.Condition) *recipe.Condition { return &c }

func TestNumericCompareGuardAndStageUseCurrentReadings(t *testing.T) {
	c := currentNumericComparison()
	choices := []recipe.Choice{{ID: "enough", When: &c}, {ID: "wait", Fallback: true}}
	for raw, want := range map[string]string{"8": "enough", "5": "enough", "4": "wait", "8/10": "wait", "": "wait"} {
		readings := map[string]string{"owned": raw, "required": "5"}
		state := blackboard.WorldState{ROIReadings: readings}
		if got := eligibleChoices(choices, state); len(got) != 1 || got[0].ID != want {
			t.Fatalf("guard for %q: %+v", raw, got)
		}
		r := &recipe.Recipe{Stages: []recipe.Stage{{ID: "enough", Until: &c}}}
		e := &Engine{Recipe: r}
		changed, err := e.verifyStage(state, readings, nil, false)
		if err != nil || changed != (want == "enough") {
			t.Fatalf("stage for %q: changed=%t err=%v", raw, changed, err)
		}
	}
}
