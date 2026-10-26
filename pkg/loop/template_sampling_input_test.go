package loop

import (
	"context"
	"image"
	"image/draw"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestHalfPixelTapMatchRechecksCurrentFullCandidateSet(t *testing.T) {
	scene, tmpl, box := samplingFixture(20)
	duplicate := image.NewRGBA(scene.Bounds())
	draw.Draw(duplicate, duplicate.Bounds(), scene, scene.Bounds().Min, draw.Src)
	draw.Draw(duplicate, tmpl.Bounds().Add(image.Pt(60, 10)), tmpl, tmpl.Bounds().Min, draw.Src)
	e, roi := samplingEngine(tmpl)
	driver := &matchDriver{Driver: sim.New(nil, 4), frames: []image.Image{scene, duplicate}}
	e.Driver, e.Runner = driver, &actuator.Runner{Driver: driver}
	e.Blackboard = blackboard.New(recipe.Navigation{})
	e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"target": {{X: 1, Y: 1, W: 2, H: 2}}})
	e.configureMatchLocator()
	step := recipe.Step{Action: "tap_match", ROI: "target"}
	if err := e.Runner.Step(context.Background(), step); err != nil {
		t.Fatal(err)
	}
	if driver.caps != 1 || len(driver.Taps()) != 1 || driver.Taps()[0] != box.Min.Add(box.Size().Div(2)) {
		t.Fatalf("did not use live fractional target: caps=%d taps=%v", driver.caps, driver.Taps())
	}
	// A nominal best reading still exists, but it is not input authorization.
	text, blocks, err := e.recognizeROI(context.Background(), duplicate, "target", roi, e.templates)
	if err != nil || !strings.HasPrefix(text, "match ") || len(blocks) != 1 {
		t.Fatalf("ordinary best reading: %s %+v %v", text, blocks, err)
	}
	if err := e.Runner.Step(context.Background(), step); err == nil {
		t.Fatal("multiple fresh targets authorized a tap")
	}
	if driver.caps != 2 || len(driver.Taps()) != 1 {
		t.Fatalf("ambiguous action sent input: caps=%d taps=%v", driver.caps, driver.Taps())
	}
	roi.MaxMatches = 2
	text, blocks, err = e.recognizeROI(context.Background(), duplicate, "target", roi, e.templates)
	if err != nil || !strings.HasPrefix(text, "matches 2 ") || len(blocks) != 2 || !strings.Contains(text, "phase 0.5,0.5") {
		t.Fatalf("complete match reading lost candidates/phase: %s %+v %v", text, blocks, err)
	}
}
