package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestFlashRejectsStaticBackgroundAndFallingColor(t *testing.T) {
	e := &Engine{}
	roi := recipe.ROI{Type: "color", Rect: [4]float64{0, 0, 1, 1}, Color: "gold_flash", Tolerance: .18, Threshold: .025, MinIncrease: .006}
	for i, sample := range []struct {
		width int
		flash bool
	}{{10, false}, {10, false}, {15, true}, {15, false}, {1, false}, {2, false}, {10, true}} {
		img := image.NewRGBA(image.Rect(0, 0, 100, 100))
		draw.Draw(img, image.Rect(0, 0, sample.width, 100), &image.Uniform{color.RGBA{255, 224, 64, 255}}, image.Point{}, draw.Src)
		text, _, err := e.recognizeROI(context.Background(), img, "flash", roi, nil)
		if err != nil || (text != "") != sample.flash {
			t.Fatalf("sample %d width=%d: reading=%q err=%v", i, sample.width, text, err)
		}
	}
}

type cooldownDriver struct {
	*sim.Driver
	keys []string
}

func (d *cooldownDriver) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, key)
	return nil
}

func TestReflexCooldownLeavesRoomForNormalCombat(t *testing.T) {
	r := &recipe.Recipe{Version: "1.0", Name: "cooldown", Target: recipe.Target{Driver: "sim"}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"flash": {Type: "ocr_text", Rect: [4]float64{0, 0, 1, 1}}}}}
	r.Choices = []recipe.Choice{
		{ID: "parry", Reflex: true, CooldownMS: 2500, When: &recipe.Condition{ROI: "flash", Empty: true}, Steps: []recipe.Step{{Action: "key_tap", Key: "SPACE"}}},
		{ID: "combo", Fallback: true, Steps: []recipe.Step{{Action: "key_tap", Key: "E"}, {Action: "key_tap", Key: "E"}}},
		{ID: "done", Complete: true, When: &recipe.Condition{ROI: "flash", Equals: "finished"}, Steps: []recipe.Step{{Action: "wait", DurationMS: 1}}},
	}
	r.Defaults()
	d := &cooldownDriver{Driver: sim.New(nil, 4)}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 5}).Run(context.Background())
	want := []string{"SPACE", "E", "E", "E", "E", "SPACE", "E", "E"}
	if !errors.Is(err, ErrTickLimit) || res.Reflexes != 2 || !slices.Equal(d.keys, want) {
		t.Fatalf("cooldown did not protect combos: keys=%v result=%+v err=%v", d.keys, res, err)
	}
}
