package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type freshTextDriver struct {
	*sim.Driver
	captures int
	blocks   func(int) []bridge.TextBlock
	onRead   func(int)
	taps     []image.Point
}

func (d *freshTextDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	d.captures++
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	img.SetRGBA(0, 0, color.RGBA{R: uint8(d.captures), A: 255})
	return img, nil, nil
}

func (d *freshTextDriver) RecognizeROI(_ context.Context, img image.Image, _ [4]float64, _ string) (string, []bridge.TextBlock, error) {
	r, _, _, _ := img.At(0, 0).RGBA()
	frame := int(r >> 8)
	blocks := d.blocks(frame)
	var labels []string
	for _, b := range blocks {
		labels = append(labels, b.Text)
	}
	if d.onRead != nil {
		d.onRead(frame)
	}
	return strings.Join(labels, " "), blocks, nil
}

func (d *freshTextDriver) Tap(ctx context.Context, x, y int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.taps = append(d.taps, image.Pt(x, y))
	return nil
}

func textConfirm(x int) bridge.TextBlock {
	return bridge.TextBlock{Text: "Confirm", X: x, Y: 60, W: 60, H: 30, Confidence: .99}
}

func freshTextEngine(blocks func(int) []bridge.TextBlock) (*Engine, *freshTextDriver) {
	r := terminalRecipe()
	r.Stages = nil
	r.Perception.ROIs["status"] = recipe.ROI{Type: "screen_text", Rect: [4]float64{0, 0, 1, 1}}
	r.Choices = []recipe.Choice{{ID: "cleanup", Reflex: true, StopAfter: true, StopTimeoutMS: 1000,
		When: &recipe.Condition{ROI: "status", Contains: "Confirm"}, Steps: []recipe.Step{
			{Action: "wait_until", Until: &recipe.Condition{ROI: "status", Contains: "Confirm"}, TimeoutMS: 100},
			{Action: "tap_text", Text: "Confirm", ROI: "status"},
		}}}
	d := &freshTextDriver{Driver: sim.New(nil, 1), blocks: blocks}
	return &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, MaxTicks: 3}, d
}

func TestTapTextRechecksSameFrameAfterSuccessfulWaitAndSafetyCheck(t *testing.T) {
	// Frames 1..4 are selection, cleanup preflight, successful wait, and the
	// normal BeforeStep safety check. The label changes only at tap grounding.
	for _, mode := range []string{"moved", "removed", "ambiguous", "verification", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e, d := freshTextEngine(func(frame int) []bridge.TextBlock {
				if frame < 5 {
					return []bridge.TextBlock{textConfirm(20)}
				}
				switch mode {
				case "removed":
					return []bridge.TextBlock{{Text: "Different page", X: 10, Y: 10, W: 100, H: 20}}
				case "ambiguous":
					return []bridge.TextBlock{textConfirm(20), textConfirm(200)}
				case "verification":
					return []bridge.TextBlock{textConfirm(200), {Text: "verify", X: 10, Y: 10, W: 80, H: 20}}
				default:
					return []bridge.TextBlock{textConfirm(200)}
				}
			})
			if mode == "cancelled" {
				d.onRead = func(frame int) {
					if frame == 5 {
						cancel()
					}
				}
			}
			res, err := e.Run(ctx)
			if !errors.Is(err, ErrReflexStopped) || res.Completed || d.captures < 5 {
				t.Fatalf("result=%+v err=%v captures=%d", res, err, d.captures)
			}
			if mode == "moved" {
				if len(d.taps) != 1 || !d.taps[0].In(image.Rect(200, 60, 260, 90)) {
					t.Fatalf("tap used stale selection/wait box: %v", d.taps)
				}
			} else if len(d.taps) != 0 {
				t.Fatalf("unsafe fresh page still clicked: %v", d.taps)
			}
			if mode == "verification" && !strings.Contains(err.Error(), "user action required: anomaly verification") {
				t.Fatal(err)
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestTapTextRepeatRelocatesAfterEachTap(t *testing.T) {
	var d *freshTextDriver
	e, driver := freshTextEngine(func(int) []bridge.TextBlock {
		if len(d.taps) == 0 {
			return []bridge.TextBlock{textConfirm(20)}
		}
		return nil
	})
	d = driver
	e.Recipe.Choices[0].Steps[1].Repeat = 2
	_, err := e.Run(context.Background())
	if !errors.Is(err, ErrReflexStopped) || !strings.Contains(err.Error(), "found 0") || len(d.taps) != 1 {
		t.Fatalf("second tap reused the previous page: err=%v taps=%v", err, d.taps)
	}
}

func TestUniqueTextBlockRejectsInvalidOrAmbiguousBounds(t *testing.T) {
	b := textConfirm(20)
	for _, blocks := range [][]bridge.TextBlock{nil, {b, textConfirm(200)}, {{Text: "Confirm", X: 319, Y: 60, W: 60, H: 30}}, {{Text: "Confirm", X: 20, Y: 60, W: 0, H: 30}}} {
		if _, err := uniqueTextBlock("confirm", blocks, image.Rect(0, 0, 320, 180)); err == nil {
			t.Fatalf("accepted absent/ambiguous/invalid boxes: %+v", blocks)
		}
	}
	duplicate := b
	duplicate.Confidence = .8
	if got, err := uniqueTextBlock("confirm", []bridge.TextBlock{b, duplicate}, image.Rect(0, 0, 320, 180)); err != nil || got.X != b.X {
		t.Fatalf("same physical text returned by overlapping ROIs was ambiguous: %+v %v", got, err)
	}
}

func TestTapTextRejectsInactiveROIWithoutCapture(t *testing.T) {
	for _, roi := range []string{"absent", "status"} {
		e, d := freshTextEngine(func(int) []bridge.TextBlock { return []bridge.TextBlock{textConfirm(20)} })
		e.mapOnly = map[string]bool{"status": true}
		if _, err := e.locateFreshText(context.Background(), "Confirm", roi); err == nil || d.captures != 0 {
			t.Fatalf("ROI=%q err=%v captures=%d", roi, err, d.captures)
		}
	}
}
