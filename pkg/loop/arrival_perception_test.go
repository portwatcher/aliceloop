package loop

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type arrivalFrameDriver struct {
	*sim.Driver
	frame  image.Image
	text   string
	keys   []string
	cancel context.CancelFunc
}

func (d *arrivalFrameDriver) Screencap(context.Context) (image.Image, []byte, error) {
	if d.cancel != nil {
		d.cancel()
	}
	return d.frame, []byte{1, 2, 3}, nil
}

func (d *arrivalFrameDriver) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return d.text, nil, nil
}

func (d *arrivalFrameDriver) KeyTap(_ context.Context, key string) error {
	d.keys = append(d.keys, key)
	return nil
}

func arrivalFrameRecipe() *recipe.Recipe {
	r := FlightRecipe()
	r.Navigation.Steering = recipe.SteeringGround
	r.Navigation.HUDMarker.Distance = ""
	r.Stages = r.Stages[:1]
	r.Stages[0].Until = &recipe.Condition{ROI: "dock_prompt", Contains: "DOCK"}
	r.Perception.ROIs = map[string]recipe.ROI{
		"nav_marker":  {Rect: [4]float64{0, 0, 1, 1}, Type: "color_component", Component: &recipe.ColorComponent{Hue: [2]float64{330, 350}, MinSaturation: .7, MinValue: .7, MinArea: .002, MaxArea: .1}},
		"dock_prompt": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"},
	}
	r.Choices = []recipe.Choice{{ID: "unsafe_fallback", Stage: r.Stages[0].ID, When: &recipe.Condition{ROI: "nav_marker", Empty: true}, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}}}}
	r.Escalation = &recipe.Escalation{StopOnly: true, Anomalies: []recipe.Anomaly{{ID: "verify", When: recipe.Condition{ROI: "dock_prompt", Contains: "VERIFY"}, NeedsUser: true}}}
	return r
}

func TestIndependentArrivalBeforeAmbiguousNavigationSignal(t *testing.T) {
	for _, mode := range []string{"arrived", "ongoing", "hazard", "dependent", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			r := arrivalFrameRecipe()
			d := &arrivalFrameDriver{Driver: sim.New(nil, 1), frame: componentFrame(image.Rect(40, 150, 60, 180), image.Rect(560, 150, 580, 180)), text: "DOCK"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "ongoing":
				d.text = "world"
			case "hazard":
				d.text = "DOCK VERIFY"
			case "dependent":
				r.Stages[0].Until = &recipe.Condition{ROI: "nav_marker", Empty: true}
			case "cancelled":
				d.cancel = cancel
			}
			res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 1}).Run(ctx)
			if len(d.keys) != 0 {
				t.Fatalf("input with ambiguous target: %v", d.keys)
			}
			if mode == "arrived" {
				if err != nil || !res.Completed {
					t.Fatalf("independent arrival lost: %+v %v", res, err)
				}
				return
			}
			if err == nil || res.Completed {
				t.Fatalf("unexpected completion: %+v %v", res, err)
			}
			switch mode {
			case "hazard":
				if !strings.Contains(err.Error(), "user action required: anomaly verify") {
					t.Fatal(err)
				}
			case "cancelled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			default:
				if !errors.Is(err, ocr.ErrAmbiguousColorComponent) {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestDeferredMarkerExcludesAllVerificationDependencies(t *testing.T) {
	for _, mode := range []string{"goal", "safety", "snapshot", "delta", "while", "skip"} {
		t.Run(mode, func(t *testing.T) {
			r := arrivalFrameRecipe()
			marker := &recipe.Condition{ROI: "nav_marker", Empty: true}
			switch mode {
			case "goal":
				r.Goal = marker
			case "safety":
				r.Escalation.Anomalies[0].When = *marker
			case "snapshot":
				r.Stages[0].Snapshot = []string{"nav_marker"}
			case "delta":
				r.Stages[0].VerifyDelta = []recipe.NumericDelta{{ROI: "nav_marker"}}
			case "while":
				r.Stages[0].Repeat = &recipe.StageRepeat{While: *marker}
			case "skip":
				r.Stages = append(r.Stages, recipe.Stage{ID: "end", Repeat: &recipe.StageRepeat{From: r.Stages[0].ID, SkipWhen: marker}})
			}
			if (&Engine{Recipe: r}).independentHUDMarker("nav_marker") {
				t.Fatalf("%s dependency ignored", mode)
			}
		})
	}
}
