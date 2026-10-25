package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type focusDriver struct {
	*sim.Driver
	labels                     []string
	selected, captures, wheels int
	keys                       []string
	mode                       string
	panel                      bool
	frames                     map[image.Image][]bridge.TextBlock
}

func (d *focusDriver) Screencap(context.Context) (image.Image, []byte, error) {
	d.captures++
	if d.captures == 2 {
		switch d.mode {
		case "fresh target":
			d.selected = len(d.labels) - 1
		case "fresh hazard", "fresh complete":
			d.panel = true
		}
	}
	if d.mode == "changed group" && d.captures == 4 {
		d.labels[0] = "Different"
	}
	im := image.NewRGBA(image.Rect(0, 0, 640, 360))
	im.Set(0, 0, color.RGBA{uint8(d.captures), 0, 0, 255})
	var blocks []bridge.TextBlock
	for i, label := range d.labels {
		blocks = append(blocks, bridge.TextBlock{Text: label, Confidence: 1, X: 280, Y: 100 + 40*i, W: len(label) * 12, H: 20})
	}
	if d.mode != "missing" && !(d.mode == "fresh missing" && d.captures == 2) && !d.panel {
		cap := image.Rect(200, 100+40*d.selected, 224, 120+40*d.selected)
		draw.Draw(im, cap, &image.Uniform{color.White}, image.Point{}, draw.Src)
		if d.mode == "duplicate" {
			draw.Draw(im, image.Rect(180, 140, 204, 160), &image.Uniform{color.White}, image.Point{}, draw.Src)
		}
	}
	if d.panel {
		text := "Materials"
		if d.mode == "fresh hazard" {
			text = "Materials VERIFY"
		}
		blocks = []bridge.TextBlock{{Text: text, Confidence: 1, X: 50, Y: 50, W: 150, H: 20}}
	}
	if d.frames == nil {
		d.frames = map[image.Image][]bridge.TextBlock{}
	}
	d.frames[im] = blocks
	return im, nil, nil
}

func (d *focusDriver) RecognizeROI(_ context.Context, im image.Image, _ [4]float64, mode string) (string, []bridge.TextBlock, error) {
	if blocks, ok := d.frames[im]; ok {
		var labels []string
		for _, b := range blocks {
			labels = append(labels, b.Text)
		}
		return strings.Join(labels, " "), blocks, nil
	}
	// The only unregistered image is the detected key-cap crop, enlarged
	// from this same frame. No capture is permitted while recognizing it.
	key := "F"
	if d.mode == "wrong key" {
		key = "E"
	}
	h := bridge.TextBlock{Text: key, Confidence: 1, X: im.Bounds().Dx()/2 - 10, Y: im.Bounds().Dy()/2 - 15, W: 20, H: 30}
	switch d.mode {
	case "zero glyph":
		h.W = 0
	case "invalid glyph":
		h.X = im.Bounds().Max.X
	case "padding glyph":
		h.X, h.W = 0, 10
	case "duplicate glyph":
		return key, []bridge.TextBlock{h, h}, nil
	}
	return key, []bridge.TextBlock{h}, nil
}

func (d *focusDriver) Wheel(_ context.Context, at *image.Point, n int) error {
	if at != nil || n != 1 {
		panic("focus input used a coordinate or multiple notches")
	}
	d.wheels++
	if d.mode == "cycle" {
		d.selected = (d.selected + 1) % 2
	} else if d.mode != "blocked" {
		d.selected++
	}
	return nil
}

func (d *focusDriver) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, key)
	if d.mode != "no result" {
		d.panel = true
	}
	return nil
}

func focusRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "focus", Target: recipe.Target{Driver: "sim"},
		Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"screen": {Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}}},
		Stages:     []recipe.Stage{{ID: "open", UI: &recipe.UIGoal{Goal: "Open material panel", Focus: &recipe.UIFocus{KeyHint: "F", Target: "Craft", ScrollDY: 1, MaxSteps: 6}}, Until: &recipe.Condition{ROI: "screen", Contains: "Materials"}}},
		Escalation: &recipe.Escalation{StopOnly: true, NoChangeRepeats: 3, Anomalies: []recipe.Anomaly{{ID: "verify", NeedsUser: true, When: recipe.Condition{ROI: "screen", Contains: "VERIFY"}}}}}
	r.Defaults()
	return r
}

func TestUIFocusScrollsReobservesAndActivatesOnce(t *testing.T) {
	for _, mode := range []string{"normal", "fresh target", "fresh complete", "fresh hazard", "fresh missing", "no result", "blocked", "cycle", "limit", "missing", "duplicate", "wrong key", "zero glyph", "invalid glyph", "padding glyph", "duplicate glyph", "changed group", "avoid"} {
		t.Run(mode, func(t *testing.T) {
			r := focusRecipe()
			d := &focusDriver{Driver: sim.New(nil, 1), labels: []string{"One", "Two", "Three", "Craft"}, mode: mode}
			if mode == "limit" {
				r.Stages[0].UI.Focus.MaxSteps = 2
			}
			if mode == "avoid" {
				r.Stages[0].UI.Avoid = []string{"One"}
			}
			res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 16}).Run(context.Background())
			complete := mode == "normal" || mode == "fresh target" || mode == "fresh complete"
			if res.Completed != complete || (err == nil) != complete {
				t.Fatalf("result=%+v error=%v wheels=%d keys=%v", res, err, d.wheels, d.keys)
			}
			wantWheels := map[string]int{"normal": 3, "fresh target": 0, "fresh complete": 0, "fresh hazard": 0, "no result": 3, "blocked": 3, "cycle": 2, "limit": 2, "changed group": 1}[mode]
			wantKeys := 0
			if mode == "normal" || mode == "fresh target" || mode == "no result" {
				wantKeys = 1
			}
			if d.wheels != wantWheels || len(d.keys) != wantKeys || len(d.keys) > 0 && d.keys[0] != "F" {
				t.Fatalf("unexpected inputs: wheels=%d want%d keys=%v want%d error=%v", d.wheels, wantWheels, d.keys, wantKeys, err)
			}
			if mode == "blocked" || mode == "no result" {
				if !strings.Contains(err.Error(), "3") {
					t.Fatalf("missing unchanged-observation bound: %v", err)
				}
			}
		})
	}
}

func TestUIFocusMissingHintDoesNotBlockGuardedAction(t *testing.T) {
	r := focusRecipe()
	r.Choices = []recipe.Choice{{ID: "handle_overlay", Stage: "open", When: &recipe.Condition{ROI: "screen", Contains: "One"}, Steps: []recipe.Step{{Action: "key_tap", Key: "H"}}}}
	d := &focusDriver{Driver: sim.New(nil, 1), labels: []string{"One", "Craft"}, mode: "missing"}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 5}).Run(context.Background())
	if err != nil || !res.Completed || d.wheels != 0 || len(d.keys) != 1 || d.keys[0] != "H" {
		t.Fatalf("guarded action lost priority: result=%+v error=%v wheel=%d keys=%v", res, err, d.wheels, d.keys)
	}
}
