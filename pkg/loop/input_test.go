package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// genshinInputs stands in for the game: the interaction wheel highlights one
// option and the wheel moves the highlight; a vertical charge bar fills while
// LMB is held, and its top cell turns gold once the bar is complete.
type genshinInputs struct {
	*sim.Driver
	options  []string
	index    int
	pressed  bool
	charge   int
	fullAt   int
	released []int
}

func (g *genshinInputs) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if g.pressed {
		g.charge++
	}
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	if g.charge >= g.fullAt {
		draw.Draw(img, image.Rect(100, 10, 110, 20), &image.Uniform{color.RGBA{255, 215, 0, 255}}, image.Point{}, draw.Src)
	}
	return img, nil, nil
}
func (g *genshinInputs) RecognizeROI(_ context.Context, _ image.Image, _ [4]float64, _ string) (string, []bridge.TextBlock, error) {
	return g.options[g.index], nil, nil
}
func (g *genshinInputs) Wheel(_ context.Context, at *image.Point, notches int) error {
	if at != nil {
		return nil // the interaction wheel scrolls at the cursor
	}
	g.index = max(0, min(len(g.options)-1, g.index+notches))
	return nil
}
func (g *genshinInputs) KeyDown(_ context.Context, key string) error {
	if strings.ToUpper(key) == "LMB" {
		g.pressed = true
	}
	return nil
}
func (g *genshinInputs) KeyUp(_ context.Context, key string) error {
	if strings.ToUpper(key) == "LMB" && g.pressed {
		g.pressed = false
		g.released = append(g.released, g.charge)
		g.charge = 0
	}
	return nil
}

func genshinInputsRecipe(t *testing.T, chargeTimeoutMS int) *recipe.Recipe {
	r := &recipe.Recipe{
		Version: "1.0",
		Name:    "genshin_inputs",
		Target:  recipe.Target{Driver: "sim", Platform: "windows"},
		Perception: recipe.Perception{TickIntervalMS: 5, ROIs: map[string]recipe.ROI{
			"interact_highlight": {Rect: [4]float64{0.6, 0.45, 0.2, 0.06}, Type: "ocr_text"},
			"charge_bar_top":     {Rect: [4]float64{0.5, 0.1, 0.05, 0.1}, Type: "color", Color: "#FFD700", Tolerance: 0.1, Threshold: 0.6},
		}},
		Stages: []recipe.Stage{{ID: "select", Until: &recipe.Condition{ROI: "interact_highlight", Contains: "合成"}}, {ID: "combat"}},
		Choices: []recipe.Choice{
			{ID: "scroll_interactions", Stage: "select", Description: "scroll until 合成 is highlighted",
				When:  &recipe.Condition{ROI: "interact_highlight", NotContains: "合成"},
				Steps: []recipe.Step{{Action: "wheel", DY: 1}}},
			{ID: "charged_attack", Stage: "combat", Description: "hold LMB until the charge bar completes", Complete: true,
				Steps: []recipe.Step{
					{Action: "mouse_down", Key: "LMB"},
					{Action: "wait_until", Until: &recipe.Condition{ROI: "charge_bar_top", NotEmpty: true}, TimeoutMS: chargeTimeoutMS},
					{Action: "mouse_up", Key: "LMB"},
				}},
		},
	}
	r.Defaults()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEngineScrollsUntilHighlightedAndHoldsUntilChargeCompletes(t *testing.T) {
	r := genshinInputsRecipe(t, 2000)
	g := &genshinInputs{Driver: sim.New(nil, 4), options: []string{"传送", "对话：凯瑟琳", "合成", "锻造"}, fullAt: 3}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e := &Engine{Recipe: r, Driver: g, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 20}
	result, err := e.Run(ctx)
	if err != nil || !result.Completed || result.StagesCompleted != 2 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if g.options[g.index] != "合成" {
		t.Fatalf("scrolled to %q", g.options[g.index])
	}
	if len(g.released) != 1 || g.released[0] < 3 || g.pressed {
		t.Fatalf("LMB released after %v charge frames, still pressed=%t", g.released, g.pressed)
	}
}

func TestEngineReleasesHeldButtonWhenChargeIsNeverObserved(t *testing.T) {
	r := genshinInputsRecipe(t, 30)
	g := &genshinInputs{Driver: sim.New(nil, 4), options: []string{"合成"}, fullAt: 1 << 30}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e := &Engine{Recipe: r, Driver: g, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 4}
	result, err := e.Run(ctx)
	if result.Completed || err == nil {
		t.Fatalf("completed without observing the charge: %+v %v", result, err)
	}
	if g.pressed || len(g.released) == 0 {
		t.Fatalf("LMB pressed=%t after %d releases", g.pressed, len(g.released))
	}
}
