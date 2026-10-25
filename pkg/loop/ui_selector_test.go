package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestUISelectorUsesObservedControlWithoutDecider(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{30, 40, 60, 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(100, 70, 150, 120), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(102, 72, 148, 118), image.NewUniform(color.RGBA{80, 60, 40, 255}), image.Point{}, draw.Src)
	var frame bytes.Buffer
	if err := png.Encode(&frame, img); err != nil {
		t.Fatal(err)
	}
	selector := &recipe.UISelector{AnchorPattern: `^4$`, Below: "Options", Above: "Details", Adjacent: "left", Shape: "square"}
	r := &recipe.Recipe{Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"screen": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"}}}, Stages: []recipe.Stage{{ID: "open", UI: &recipe.UIGoal{Goal: "Open row control", Selector: selector}}}}
	bb := blackboard.New(recipe.Navigation{})
	blocks := []bridge.TextBlock{{Text: "Options", Confidence: 1, X: 100, Y: 10, W: 100, H: 20}, {Text: "Details", Confidence: 1, X: 100, Y: 300, W: 100, H: 20}, {Text: "4", Confidence: 1, X: 160, Y: 90, W: 20, H: 20}}
	bb.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks})
	e := &Engine{Recipe: r, Blackboard: bb}
	// A nil Decider deliberately proves this path cannot issue ranking calls.
	a, reason, err := e.uiAction(context.Background(), blackboard.WorldState{}, nil, frame.Bytes())
	if err != nil || reason != "" || a == nil || a.block == nil {
		t.Fatalf("action=%+v reason=%s err=%v", a, reason, err)
	}
	b := a.block
	if !image.Pt(125, 95).In(image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)) {
		t.Fatalf("wrong tap box %+v", b)
	}
	for _, avoided := range []string{"4", "Options"} {
		r.Stages[0].UI.Avoid = []string{avoided}
		if a, reason, err := e.uiAction(context.Background(), blackboard.WorldState{}, nil, frame.Bytes()); err != nil || a != nil || reason == "" {
			t.Fatalf("avoided %q did not stop: %+v %q %v", avoided, a, reason, err)
		}
	}
	r.Stages[0].UI.Avoid = nil
	// Avoid applies to text inside an associated control too, even though
	// the numeric anchor outside the control itself is allowed.
	bb.SetBlocks(map[string][]bridge.TextBlock{"screen": append(append([]bridge.TextBlock(nil), blocks...), bridge.TextBlock{Text: "Purchase", Confidence: 1, X: 105, Y: 85, W: 40, H: 15})})
	r.Stages[0].UI.Avoid = []string{"Purchase"}
	if a, reason, err := e.uiAction(context.Background(), blackboard.WorldState{}, nil, frame.Bytes()); err != nil || a != nil || reason == "" {
		t.Fatalf("avoided control label did not stop: %+v %q %v", a, reason, err)
	}
	r.Stages[0].UI.Avoid = nil
	bb.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks[:2]})
	if a, reason, err := e.uiAction(context.Background(), blackboard.WorldState{}, nil, frame.Bytes()); err != nil || a != nil || reason == "" {
		t.Fatalf("missing anchor did not stop: %+v %q %v", a, reason, err)
	}
}
