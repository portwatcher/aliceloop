package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type componentFrameDriver struct {
	bridge.TargetDriver // Unexpected input or cloud OCR calls fail this test.
	frames              []image.Image
	captures            int
}

func (d *componentFrameDriver) Screencap(context.Context) (image.Image, []byte, error) {
	img := d.frames[d.captures]
	d.captures++
	return img, nil, nil
}

func (d *componentFrameDriver) RecognizeROI(_ context.Context, img image.Image, _ [4]float64, _ string) (string, []bridge.TextBlock, error) {
	if img != d.frames[d.captures-1] {
		panic("OCR used another frame")
	}
	return "world", nil, nil
}

func componentFrame(boxes ...image.Rectangle) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	for _, b := range boxes {
		draw.Draw(img, b, image.NewUniform(color.RGBA{240, 20, 90, 255}), image.Point{}, draw.Src)
	}
	return img
}

func componentEngine(t *testing.T, d *componentFrameDriver) *Engine {
	t.Helper()
	r := FlightRecipe()
	r.Navigation.Steering = recipe.SteeringGround
	r.Navigation.HUDMarker.Distance = ""
	r.Perception.ROIs = map[string]recipe.ROI{
		"nav_marker":  {Rect: [4]float64{0, 0, 1, 1}, Type: "color_component", Component: &recipe.ColorComponent{Hue: [2]float64{330, 350}, MinSaturation: .7, MinValue: .7, MinArea: .002, MaxArea: .1}},
		"dock_prompt": {Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"},
	}
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(r.Navigation)}
	var err error
	e.nav, err = newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	e.names = sortedROINames(r)
	e.resetEscalation()
	return e
}

func TestColorComponentHUDUsesFreshFrameAndNeverWalksWithoutTarget(t *testing.T) {
	d := &componentFrameDriver{frames: []image.Image{
		componentFrame(image.Rect(40, 150, 60, 180)),
		componentFrame(image.Rect(560, 150, 580, 180)),
		componentFrame(),
		componentFrame(image.Rect(40, 150, 60, 180), image.Rect(560, 150, 580, 180)),
	}}
	e := componentEngine(t, d)
	for i := range d.frames {
		obs, err := e.perceive(context.Background())
		if i == 3 {
			if err == nil || !strings.Contains(err.Error(), "ambiguous") {
				t.Fatalf("ambiguous current signal accepted: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		e.Blackboard.Observe(obs.readings, time.Unix(int64(i+1), 0))
		_, problem, err := e.observeNavigation(context.Background(), obs, time.Unix(int64(i+1), 0))
		if err != nil || problem != "" {
			t.Fatal(problem, err)
		}
		cmd, ok := e.nav.command(nil, false)
		if !ok {
			t.Fatal("no steering choice")
		}
		want := []string{"turn_left", "turn_right", "search_marker"}[i]
		if cmd.Choice.ID != want || e.nav.arrived() {
			t.Fatalf("stale bearing or invented arrival: %+v", cmd)
		}
		if i == 2 {
			if e.nav.view.Status.BearingKnown || e.nav.observed || e.nav.lastKnown || len(obs.blocks["nav_marker"]) != 0 {
				t.Fatal("lost signal reused last target")
			}
			for _, s := range cmd.Choice.Steps {
				if s.Action == "key_hold" || s.Action == "key_tap" {
					t.Fatalf("walked with missing target: %+v", s)
				}
			}
		}
		if d.captures != i+1 {
			t.Fatal("extra capture blended observations")
		}
	}
}

func TestColorComponentAreaAnimationDoesNotBypassNavigationStop(t *testing.T) {
	d := &componentFrameDriver{}
	for i := 0; i < 4; i++ {
		d.frames = append(d.frames, componentFrame(image.Rect(310-i, 165-i, 330+i, 195+i)))
	}
	e := componentEngine(t, d)
	for i := range d.frames {
		obs, err := e.perceive(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		now := time.Unix(int64(i+1), 0)
		e.Blackboard.Observe(obs.readings, now)
		state, problem, err := e.observeNavigation(context.Background(), obs, now)
		if err != nil || problem != "" {
			t.Fatal(problem, err)
		}
		problem, _ = e.detectProblem(state, obs.readings, now, 0, nil)
		if i == 3 {
			if !strings.Contains(problem, "no observable change after 3") {
				t.Fatalf("size animation masqueraded as progress: %q", problem)
			}
		} else if problem != "" {
			t.Fatal(problem)
		}
		e.noteExecuted(recipe.Choice{ID: "move_forward_probe", Moves: true}, true)
	}
}
