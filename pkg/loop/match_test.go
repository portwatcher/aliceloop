package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type matchDriver struct {
	*sim.Driver
	frames []image.Image
	caps   int
}

func (d *matchDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	i := min(d.caps, len(d.frames)-1)
	d.caps++
	return d.frames[i], nil, ctx.Err()
}

func matchTestIcon(w, h int, c color.RGBA) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	draw.Draw(im, image.Rect(w/4, h/4, w*3/4, h*3/4), image.NewUniform(color.RGBA{240, 240, 240, 255}), image.Point{}, draw.Src)
	return im
}

func matchTestEngine(targets, anchors []image.Point) (*Engine, *matchDriver) {
	icon := matchTestIcon(10, 12, color.RGBA{25, 120, 225, 255})
	anchor := matchTestIcon(12, 10, color.RGBA{235, 80, 30, 255})
	frame := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for _, at := range targets {
		draw.Draw(frame, icon.Bounds().Add(at), icon, image.Point{}, draw.Src)
	}
	for _, at := range anchors {
		draw.Draw(frame, anchor.Bounds().Add(at), anchor, image.Point{}, draw.Src)
	}
	r := &recipe.Recipe{Target: recipe.Target{ScreenWidth: 400, ScreenHeight: 200}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{
		"icons":  {Rect: [4]float64{0, 0, 1, 1}, Type: "template", Template: "icons.png", Threshold: .96, MaxMatches: 8},
		"anchor": {Rect: [4]float64{0, 0, 1, 1}, Type: "template", Template: "anchor.png", Threshold: .96},
	}}}
	d := &matchDriver{Driver: sim.New(nil, 4), frames: []image.Image{frame}}
	e := &Engine{Recipe: r, Driver: d, Blackboard: blackboard.New(recipe.Navigation{}), Runner: &actuator.Runner{Driver: d}}
	e.templates = map[string]image.Image{
		"icons":  matchTestIcon(20, 24, color.RGBA{25, 120, 225, 255}),
		"anchor": matchTestIcon(24, 20, color.RGBA{235, 80, 30, 255}),
	}
	e.configureMatchLocator()
	return e, d
}

func TestTapMatchUsesFreshSameFrameAndCapturedPixels(t *testing.T) {
	e, driver := matchTestEngine([]image.Point{{20, 20}, {135, 35}}, []image.Point{{145, 60}})
	// Stale boxes point elsewhere. The target must be found again, at the live
	// half-size resolution, together with the anchor on exactly one capture.
	e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"icons": {{X: 1, Y: 1, W: 10, H: 10}}})
	e.Runner.ReferenceSize, e.Runner.FrameSize = image.Pt(400, 200), image.Pt(200, 100)
	step := recipe.Step{Action: "tap_match", ROI: "icons", NearestTo: "anchor"}
	if err := e.Runner.Step(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	if driver.caps != 1 || len(driver.Taps()) != 1 || driver.Taps()[0] != (image.Pt(140, 41)) {
		t.Fatalf("stale or rescaled click: caps=%d taps=%v", driver.caps, driver.Taps())
	}
	// Panning between actions changes both target and anchor. A second action
	// must detect the new map instead of repeating the earlier target.
	_, shifted := matchTestEngine([]image.Point{{40, 20}, {160, 35}}, []image.Point{{48, 55}})
	driver.frames = append(driver.frames, shifted.frames[0])
	if err := e.Runner.Step(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	if driver.caps != 2 || driver.Taps()[1] != (image.Pt(45, 26)) {
		t.Fatalf("did not follow current map: caps=%d taps=%v", driver.caps, driver.Taps())
	}
}

func TestTapMatchRejectsUnsafeSelectionWithoutInput(t *testing.T) {
	for name, tc := range map[string]struct {
		targets, anchors []image.Point
		nearest          string
	}{
		"missing anchor":          {[]image.Point{{20, 20}}, nil, "anchor"},
		"duplicate anchor":        {[]image.Point{{20, 20}}, []image.Point{{50, 50}, {100, 50}}, "anchor"},
		"missing target":          {nil, []image.Point{{50, 50}}, "anchor"},
		"ambiguous distance":      {[]image.Point{{20, 20}, {80, 20}}, []image.Point{{49, 50}}, "anchor"},
		"multiple without anchor": {[]image.Point{{20, 20}, {80, 20}}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, driver := matchTestEngine(tc.targets, tc.anchors)
			if err := e.Runner.Step(context.Background(), recipe.Step{Action: "tap_match", ROI: "icons", NearestTo: tc.nearest}); err == nil {
				t.Fatal("unsafe selection succeeded")
			}
			if len(driver.Taps()) != 0 {
				t.Fatalf("sent an input: %v", driver.Taps())
			}
		})
	}
}

func TestMatchTextAnchorRequiresAnExactUniqueLabel(t *testing.T) {
	blocks := []bridge.TextBlock{{Text: "Workshop", W: 30, H: 10}, {Text: "Workshop supplies", W: 30, H: 10}}
	if got := exactAnchorText(blocks, " workshop "); len(got) != 1 || got[0].Text != "Workshop" {
		t.Fatalf("inexact anchor: %+v", got)
	}
	blocks = append(blocks, blocks[0])
	if got := exactAnchorText(blocks, "Workshop"); len(got) != 2 {
		t.Fatalf("ambiguity hidden: %+v", got)
	}
}
