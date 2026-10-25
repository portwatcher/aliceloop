package actuator

import (
	"context"
	"image"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type resolutionDriver struct {
	*sim.Driver
	swipe [4]int
}

func (d *resolutionDriver) Swipe(_ context.Context, x1, y1, x2, y2, _ int) error {
	d.swipe = [4]int{x1, y1, x2, y2}
	return nil
}

func TestRecipeInputsFollowCapturedClientAndOCRCoordinates(t *testing.T) {
	d := &resolutionDriver{Driver: sim.New(nil, 4)}
	r := Runner{Driver: d, Humanizer: NewHumanizer(7), ReferenceSize: image.Pt(1920, 1080), FrameSize: image.Pt(1280, 720),
		LocateText: func(context.Context, string, string) (bridge.TextBlock, error) {
			return bridge.TextBlock{X: 500, Y: 280, W: 100, H: 40}, nil
		},
	}
	for _, step := range []recipe.Step{
		{Action: "tap", X: 1680, Y: 980},
		{Action: "tap_text", Text: "Next"},
		{Action: "swipe", X1: 300, Y1: 600, X2: 900, Y2: 300, DurationMS: 100},
	} {
		if err := r.Step(context.Background(), step); err != nil {
			t.Fatal(err)
		}
	}
	taps := d.Taps()
	if len(taps) != 2 || math.Abs(float64(taps[0].X-1120)) > 3 || math.Abs(float64(taps[0].Y-653)) > 3 {
		t.Fatalf("pixel click missed resized client: %+v", taps)
	}
	if math.Abs(float64(taps[1].X-550)) > 3 || math.Abs(float64(taps[1].Y-300)) > 3 {
		t.Fatalf("OCR coordinates were scaled twice: %+v", taps[1])
	}
	if d.swipe != [4]int{200, 400, 600, 200} {
		t.Fatalf("swipe missed resized client: %v", d.swipe)
	}
	// A screen text box is already in captured pixels.
	if err := r.TapCaptured(context.Background(), 640, 360); err != nil {
		t.Fatal(err)
	}
	if last := d.Taps()[2]; math.Abs(float64(last.X-640)) > 3 || math.Abs(float64(last.Y-360)) > 3 {
		t.Fatalf("captured tap was rescaled: %+v", last)
	}
}
