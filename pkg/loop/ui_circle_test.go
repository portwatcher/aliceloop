package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func circleSelectorFrame(t *testing.T, count int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	for y := 0; y < 450; y++ {
		for x := 0; x < 800; x++ {
			v := uint8(30)
			for i := 0; i < count; i++ {
				r := math.Hypot(float64(x-100-100*i), float64(y-150))
				if r >= 28 && r <= 32 {
					v = 240
				}
			}
			img.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	var frame bytes.Buffer
	if err := png.Encode(&frame, img); err != nil {
		t.Fatal(err)
	}
	return frame.Bytes()
}

func circleSelectorEngine() *Engine {
	s := &recipe.UISelector{Shape: "circle", Below: "Rewards", Above: "Balance", Order: "leftmost", ExpectedCount: 4, IndexROI: "claimed"}
	r := &recipe.Recipe{Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"screen": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"}, "claimed": {Type: "ocr_number"}}}, Stages: []recipe.Stage{{ID: "claim", UI: &recipe.UIGoal{Goal: "Select next eligible reward", Selector: s}}}}
	bb := blackboard.New(recipe.Navigation{})
	bb.SetBlocks(map[string][]bridge.TextBlock{"screen": {{Text: "Rewards", Confidence: 1, X: 70, Y: 30, W: 100, H: 20}, {Text: "Balance", Confidence: 1, X: 70, Y: 300, W: 100, H: 20}}})
	return &Engine{Recipe: r, Blackboard: bb}
}

func TestUICircleUsesCurrentIndexAndFrameWithoutDecider(t *testing.T) {
	frame := circleSelectorFrame(t, 4)
	for i, reading := range []string{"0", "1", "2", "3"} {
		e := circleSelectorEngine() // nil decider: selection cannot call a model.
		state := blackboard.WorldState{ROIReadings: map[string]string{"claimed": reading}}
		a, reason, err := e.uiAction(context.Background(), state, nil, frame)
		if err != nil || reason != "" || a == nil || a.block == nil {
			t.Fatalf("index %s action=%+v reason=%s err=%v", reading, a, reason, err)
		}
		b := a.block
		if !image.Pt(100+100*i, 150).In(image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H)) {
			t.Fatalf("wrong observed circle: %+v", b)
		}
	}
	for _, mode := range []string{"missing index", "invalid index", "complete index", "missing circle", "extra circle", "avoided boundary", "avoided selected text"} {
		t.Run(mode, func(t *testing.T) {
			e := circleSelectorEngine()
			state := blackboard.WorldState{ROIReadings: map[string]string{"claimed": "2"}}
			current := frame
			switch mode {
			case "missing index":
				delete(state.ROIReadings, "claimed")
			case "invalid index":
				state.ROIReadings["claimed"] = "2/4"
			case "complete index":
				state.ROIReadings["claimed"] = "4"
			case "missing circle":
				current = circleSelectorFrame(t, 3)
			case "extra circle":
				current = circleSelectorFrame(t, 5)
			case "avoided boundary":
				e.Recipe.Stages[0].UI.Avoid = []string{"Rewards"}
			case "avoided selected text":
				e.Recipe.Stages[0].UI.Avoid = []string{"Purchase"}
				blocks := e.Blackboard.Blocks("screen")
				blocks = append(blocks, bridge.TextBlock{Text: "Purchase", Confidence: 1, X: 280, Y: 145, W: 40, H: 12})
				e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks})
			}
			if a, reason, err := e.uiAction(context.Background(), state, nil, current); err != nil || a != nil || reason == "" {
				t.Fatalf("unsafe action=%+v reason=%s err=%v", a, reason, err)
			}
		})
	}
}
