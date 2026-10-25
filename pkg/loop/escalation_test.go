package loop

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// screenDriver serves scripted readings for the "status" ROI and a frame
// whose content the test controls, so motion and escalation triggers can be
// exercised without hardware.
type screenDriver struct {
	*sim.Driver
	status   func() string
	frame    func() color.RGBA
	keys     []string
	captures int
}

func (d *screenDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	d.captures++
	c := color.RGBA{30, 30, 30, 255}
	if d.frame != nil {
		c = d.frame()
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	draw.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
	return img, nil, nil
}
func (d *screenDriver) RecognizeROI(_ context.Context, _ image.Image, _ [4]float64, _ string) (string, []bridge.TextBlock, error) {
	if d.status == nil {
		return "", nil, nil
	}
	return d.status(), nil, nil
}
func (d *screenDriver) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, strings.ToUpper(key))
	return nil
}
func (d *screenDriver) KeyHold(_ context.Context, key string, _ int) error {
	d.keys = append(d.keys, "hold "+strings.ToUpper(key))
	return nil
}

func plannerStub(t *testing.T, calls *int32) *planner.Planner {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"content": `{"reason":"press escape","needs_user":false,"steps":[{"action":"key_tap","key":"ESC"}]}`,
		}}}})
	}))
	t.Cleanup(srv.Close)
	return &planner.Planner{BaseURL: srv.URL, Model: "local"}
}

func menuRecipe(esc *recipe.Escalation) *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "menu", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"status": {Rect: [4]float64{0, 0, 1, .2}, Type: "ocr_text"},
	}}, Escalation: esc}
	r.Stages = []recipe.Stage{{ID: "menu", Until: &recipe.Condition{ROI: "status", Contains: "done"}}, {ID: "end"}}
	r.Choices = []recipe.Choice{
		{ID: "press", Stage: "menu", Description: "press the button", When: &recipe.Condition{ROI: "status", NotContains: "done"}, Steps: []recipe.Step{{Action: "key_tap", Key: "ENTER"}}},
		{ID: "finish", Stage: "end", Description: "finish", Complete: true, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}}},
	}
	r.Defaults()
	return r
}

func TestNoChangeTriggerAsksPlannerThenStopsAtStageCap(t *testing.T) {
	var calls int32
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "menu" }}
	e := &Engine{Recipe: menuRecipe(&recipe.Escalation{NoChangeRepeats: 3, MaxPerStage: 1}), Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 40}
	res, err := e.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "escalation limit reached for stage menu") || !strings.Contains(err.Error(), "no observable change") {
		t.Fatalf("expected per-stage cap: res=%+v err=%v", res, err)
	}
	if atomic.LoadInt32(&calls) != 1 || res.Recoveries != 1 {
		t.Fatalf("planner calls=%d recoveries=%d", calls, res.Recoveries)
	}
	escapes := 0
	for _, k := range d.keys {
		if k == "ESC" {
			escapes++
		}
	}
	if escapes != 1 {
		t.Fatalf("recovery macro executed %d times: %v", escapes, d.keys)
	}
}

func TestStageTimeoutAndUnknownScreenNeedAPlanner(t *testing.T) {
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "menu" }}
	e := &Engine{Recipe: menuRecipe(&recipe.Escalation{StageTimeoutMS: 3000}), Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 40}
	res, err := e.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "recovery needs a configured planner: stage menu exceeded 3000ms") {
		t.Fatalf("stage timeout: res=%+v err=%v", res, err)
	}
	if res.Ticks > 6 {
		t.Fatalf("timeout fired late at tick %d", res.Ticks)
	}
	// No guarded choice matches an unexpected screen; the unguarded fallback
	// keeps executing until the unknown-screen timer stops it.
	r := menuRecipe(&recipe.Escalation{UnknownScreenMS: 2000})
	r.Choices[0].When = &recipe.Condition{ROI: "status", Contains: "expected"}
	r.Choices = append(r.Choices, recipe.Choice{ID: "poke", Stage: "menu", Description: "fallback", Steps: []recipe.Step{{Action: "key_tap", Key: "SPACE"}}})
	d = &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "weird popup" }}
	res, err = (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 40}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no known screen feature for 2000ms") || res.Ticks > 5 {
		t.Fatalf("unknown screen: res=%+v err=%v", res, err)
	}
}

func TestAnomaliesAndCaptchaStopForUserWithoutPlanner(t *testing.T) {
	var calls int32
	r := menuRecipe(&recipe.Escalation{Anomalies: []recipe.Anomaly{{ID: "captcha", When: recipe.Condition{ROI: "status", Contains: "验证"}, NeedsUser: true}}})
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "安全验证" }}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 10}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "user action required: anomaly captcha") || res.Ticks != 1 || len(d.keys) != 0 {
		t.Fatalf("anomaly: res=%+v err=%v keys=%v", res, err, d.keys)
	}
	legacy := menuRecipe(nil)
	legacy.Perception.ROIs["center_prompt"] = recipe.ROI{Rect: [4]float64{0, .5, 1, .2}, Type: "ocr_text"}
	d = &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "please solve the captcha" }}
	_, err = (&Engine{Recipe: legacy, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 10}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "user action required: captcha") {
		t.Fatalf("legacy captcha: %v", err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("planner was asked to solve a captcha %d times", calls)
	}
	// An anomaly without needs_user escalates to the planner once.
	r = menuRecipe(&recipe.Escalation{Anomalies: []recipe.Anomaly{{ID: "network", When: recipe.Condition{ROI: "status", Contains: "网络"}}}})
	shown := 0
	d = &screenDriver{Driver: sim.New(nil, 4), status: func() string {
		shown++
		if shown <= 2 {
			return "网络错误"
		}
		return "done"
	}}
	res, err = (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 10}).Run(context.Background())
	if err != nil || !res.Completed || res.Recoveries != 1 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("anomaly escalation: res=%+v err=%v calls=%d", res, err, calls)
	}
}

func TestEscalationLimitsAcrossStages(t *testing.T) {
	// Each stage may ask once; the run-wide cap of two then ends the third attempt.
	var calls int32
	r := menuRecipe(&recipe.Escalation{NoChangeRepeats: 2, MaxPerStage: 1, MaxTotal: 2})
	r.Stages = []recipe.Stage{{ID: "menu", Until: &recipe.Condition{ROI: "status", Contains: "done"}}, {ID: "second", Until: &recipe.Condition{ROI: "status", Contains: "twice"}}, {ID: "end"}}
	r.Choices = append(r.Choices, recipe.Choice{ID: "again", Stage: "second", Description: "press again", When: &recipe.Condition{ROI: "status", NotContains: "twice"}, Steps: []recipe.Step{{Action: "key_tap", Key: "ENTER"}}})
	for i := range r.Choices {
		if r.Choices[i].ID == "finish" {
			r.Choices[i].Stage = "end"
		}
	}
	d := &screenDriver{Driver: sim.New(nil, 4)}
	ticks := 0
	d.status = func() string {
		ticks++
		switch {
		case ticks <= 7:
			return "menu"
		case ticks == 8:
			return "done"
		}
		return "second"
	}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: plannerStub(t, &calls), MaxTicks: 60}).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "limit reached") || res.Recoveries != 2 || res.StagesCompleted != 1 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("stage caps: res=%+v err=%v calls=%d", res, err, calls)
	}
}
