package recipe

import (
	"strings"
	"testing"
)

// The two inputs a live Genshin compile found missing: a charged attack held
// until its vertical bar fills, and scrolling the interaction wheel until the
// wanted option is highlighted.
const conditionalInputs = `version: "1.0"
name: conditional_inputs
target: {driver: auto, platform: windows, window_title: 原神, screen_width: 1920, screen_height: 1080}
perception:
  tick_interval_ms: 250
  rois:
    charge_bar_top: {rect: [0.52, 0.40, 0.006, 0.015], type: color, color: "#FFE9A6", tolerance: 0.15, threshold: 0.6}
    interact_highlight: {rect: [0.60, 0.45, 0.20, 0.06], type: ocr_text}
knowledge: {game_rules: "charged attack: hold LMB until the bar fills"}
navigation: {waypoints: []}
stages:
  - {id: select, until: {roi: interact_highlight, contains: 合成}}
  - {id: combat}
choices:
  - id: scroll_interactions
    stage: select
    description: scroll the interaction wheel one option down until 合成 is highlighted
    when: {roi: interact_highlight, not_contains: 合成}
    steps: [{action: wheel, dy: 1}, {action: wait, duration_ms: 120}]
  - id: charged_attack
    stage: combat
    description: hold LMB until the charge bar completes
    complete: true
    steps:
      - {action: mouse_down, key: LMB}
      - {action: wait_until, until: {roi: charge_bar_top, not_empty: true}, timeout_ms: 3000}
      - {action: mouse_up, key: LMB}
`

func TestConditionalHoldAndWheelRecipeValidates(t *testing.T) {
	r, err := Parse([]byte(conditionalInputs))
	if err != nil {
		t.Fatal(err)
	}
	if r.Choices[0].Steps[0].DY != 1 || r.Choices[1].Steps[0].PressedKey() != "LMB" {
		t.Fatalf("parsed steps: %+v", r.Choices)
	}
	android := *r
	android.Target = Target{Driver: "adb", Platform: "android", ADBSerial: "emulator-5554"}
	android.Choices = []Choice{android.Choices[0]}
	android.Stages = []Stage{android.Stages[0], {ID: "done"}}
	android.Choices = append(android.Choices, Choice{ID: "finish", Stage: "done", Complete: true, Steps: []Step{{Action: "wait", DurationMS: 1}}})
	if err := android.Validate(); err == nil || !strings.Contains(err.Error(), "needs x and y") {
		t.Fatalf("android wheel without a position: %v", err)
	}
	android.Choices[0].Steps[0].X, android.Choices[0].Steps[0].Y = 1500, 600
	if err := android.Validate(); err != nil {
		t.Fatalf("android wheel with a position: %v", err)
	}
	android.Choices[1].Steps = []Step{{Action: "mouse_down"}}
	if err := android.Validate(); err == nil || !strings.Contains(err.Error(), "windows target") {
		t.Fatalf("android mouse_down: %v", err)
	}
}

func TestValidateMouseButtonAndWheelSteps(t *testing.T) {
	for _, s := range []Step{
		{Action: "mouse_down"},
		{Action: "mouse_up", Key: "rmb"},
		{Action: "key_down", Key: "LMB"},
		{Action: "wheel", DY: -3, IntervalMS: 80},
		{Action: "wheel", DY: MaxWheelNotches, X: 960, Y: 540, Timing: "exact"},
	} {
		if err := s.Validate(); err != nil {
			t.Fatalf("%+v rejected: %v", s, err)
		}
	}
	for _, s := range []Step{
		{Action: "mouse_down", Key: "W"},
		{Action: "wheel"},
		{Action: "wheel", DY: MaxWheelNotches + 1},
		{Action: "wheel", DY: 1, DX: 1},
		{Action: "wheel", DY: 1, DurationMS: 100},
		{Action: "wheel", DY: 1, Repeat: 2},
		{Action: "wheel", DY: 1, Key: "MMB"},
		{Action: "wheel", DY: 1, X: -1, Y: 5},
		{Action: "wheel", DY: 1, IntervalMS: 60001},
	} {
		if s.Validate() == nil {
			t.Fatalf("invalid step accepted: %+v", s)
		}
	}
	if (Step{Action: "mouse_up"}).PressedKey() != "LMB" || (Step{Action: "key_up", Key: "lmb"}).PressedKey() != "LMB" {
		t.Fatal("mouse steps must default to LMB and keys compare in upper case")
	}
	if StepDurationMS(Step{Action: "wheel", DY: -3, IntervalMS: 100}) != 200 || StepDurationMS(Step{Action: "wheel", DY: 1, IntervalMS: 100}) != 0 {
		t.Fatal("wheel duration on the tape timeline")
	}
	if err := ValidateTapeSteps([]Step{{Action: "wheel", DY: 2, IntervalMS: 40, Timing: "exact"}, {Action: "mouse_down", Timing: "exact"}, {Action: "mouse_up", Timing: "exact"}}); err != nil {
		t.Fatalf("recorded wheel and mouse steps: %v", err)
	}
}
