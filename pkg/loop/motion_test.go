package loop

import (
	"context"
	"image/color"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func worldRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "world", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"prompt": {Rect: [4]float64{0, 0, 1, .2}, Type: "ocr_text"},
		"world":  {Rect: [4]float64{0, .2, 1, .8}, Type: "motion"},
	}}}
	r.Navigation.MotionROI = "world"
	r.Navigation.StuckTicks = 2
	r.Choices = []recipe.Choice{
		{ID: "jump", Description: "clear the obstacle", Reflex: true, When: &recipe.Condition{ROI: recipe.StuckReading, NotEmpty: true}, Steps: []recipe.Step{{Action: "key_tap", Key: "SPACE"}}},
		{ID: "craft", Description: "interact", Complete: true, When: &recipe.Condition{ROI: "prompt", Contains: "合成"}, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}}},
		{ID: "walk", Description: "walk forward", Moves: true, Steps: []recipe.Step{{Action: "key_hold", Key: "W", DurationMS: 400}}},
	}
	r.Defaults()
	return r
}

func TestMotionStillnessAfterMovingChoiceTriggersStuckReflex(t *testing.T) {
	d := &screenDriver{Driver: sim.New(nil, 4)}
	jumped := false
	d.status = func() string {
		if jumped {
			return "F 合成"
		}
		return ""
	}
	e := &Engine{Recipe: worldRecipe(), Driver: &stuckDriver{screenDriver: d, onJump: func() { jumped = true }}, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 10}
	res, err := e.Run(context.Background())
	if err != nil || !res.Completed || res.Reflexes != 1 {
		t.Fatalf("res=%+v err=%v keys=%v", res, err, d.keys)
	}
	// The first frame has nothing to compare. Two still observations after
	// walks mark the actor stuck; the reflex jumps; the prompt then appears
	// and the interaction completes.
	if strings.Join(d.keys, "|") != "hold W|hold W|SPACE|F" {
		t.Fatalf("keys=%v", d.keys)
	}
}

func TestMovingFramesDoNotCountAsStuck(t *testing.T) {
	shade := uint8(0)
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "" }, frame: func() color.RGBA {
		shade += 40
		return color.RGBA{shade, shade, shade, 255}
	}}
	res, err := (&Engine{Recipe: worldRecipe(), Driver: &stuckDriver{screenDriver: d}, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 6}).Run(context.Background())
	if err != ErrTickLimit || res.Reflexes != 0 {
		t.Fatalf("changing view was treated as stuck: res=%+v err=%v keys=%v", res, err, d.keys)
	}
	for _, k := range d.keys {
		if k == "SPACE" {
			t.Fatalf("jumped while moving: %v", d.keys)
		}
	}
}

type stuckDriver struct {
	*screenDriver
	onJump func()
}

func (d *stuckDriver) KeyTap(ctx context.Context, key string) error {
	if strings.EqualFold(key, "SPACE") && d.onJump != nil {
		d.onJump()
	}
	return d.screenDriver.KeyTap(ctx, key)
}
