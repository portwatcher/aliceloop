package loop

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func samplingFixture(size int) (*image.RGBA, *image.RGBA, image.Rectangle) {
	scene := image.NewRGBA(image.Rect(0, 0, 4*size, 3*size))
	rng := rand.New(rand.NewSource(991))
	for y := 0; y < scene.Bounds().Dy(); y++ {
		for x := 0; x < scene.Bounds().Dx(); x++ {
			scene.SetRGBA(x, y, color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255})
		}
	}
	target := image.NewRGBA(image.Rect(0, 0, size, size))
	box := target.Bounds().Add(image.Pt(size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var r, g, b int
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					c := scene.RGBAAt(size+x+dx, size+y+dy)
					r, g, b = r+int(c.R), g+int(c.G), b+int(c.B)
				}
			}
			target.SetRGBA(x, y, color.RGBA{uint8(r / 4), uint8(g / 4), uint8(b / 4), 255})
		}
	}
	return scene, target, box
}

func samplingEngine(tmpl image.Image) (*Engine, recipe.ROI) {
	roi := recipe.ROI{Type: "template", Template: "target.png", Rect: [4]float64{0, 0, 1, 1}, Threshold: .99, Sampling: "half_pixel"}
	r := &recipe.Recipe{Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"target": roi,
		"player": {Type: "template", Rect: [4]float64{0, 0, 1, 1}, Threshold: .99}}},
		Navigation: recipe.Navigation{Map: &recipe.MapView{Player: "player", TargetOcclusion: &recipe.MapTargetOcclusion{}}}}
	e := &Engine{Recipe: r, templates: map[string]image.Image{"target": tmpl}, nav: &navLoop{r: r}}
	return e, roi
}

func samplingMapFrame(img image.Image) mapObservation {
	return mapObservation{Frame: nav.Frame{Image: img, Readings: map[string]string{"player": "match 1.0"},
		Blocks: map[string][]bridge.TextBlock{"player": {{X: 1, Y: 1, W: 4, H: 4, Confidence: 1}}}}, capturedAt: time.Now()}
}

func TestHalfPixelRecognitionIsOptInAndReportsPhase(t *testing.T) {
	for _, size := range []int{12, 20, 32} {
		scene, tmpl, box := samplingFixture(size)
		e, roi := samplingEngine(tmpl)
		integer := roi
		integer.Sampling = ""
		if text, blocks, err := e.recognizeROI(context.Background(), scene, "target", integer, e.templates); err != nil || text != "" || len(blocks) != 0 {
			t.Fatalf("default integer changed: %q %+v %v", text, blocks, err)
		}
		text, blocks, err := e.recognizeROI(context.Background(), scene, "target", roi, e.templates)
		if err != nil || len(blocks) != 1 || textBlockBox(blocks[0]) != box || !strings.HasPrefix(text, "match ") || !strings.Contains(text, "phase 0.5,0.5 support") {
			t.Fatalf("half-pixel recognition: %q %+v %v", text, blocks, err)
		}
	}
}

func TestHalfPixelMapDirectAnchorUsesSameCompleteSearch(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		scene, tmpl, _ := samplingFixture(20)
		if duplicate {
			draw.Draw(scene, tmpl.Bounds().Add(image.Pt(60, 10)), tmpl, tmpl.Bounds().Min, draw.Src)
		}
		e, _ := samplingEngine(tmpl)
		frame := samplingMapFrame(scene)
		text, blocks, err := e.recognizeMapROI(context.Background(), &frame, scene, "target")
		if err != nil || len(blocks) != 1 {
			t.Fatalf("direct reading: %q %+v %v", text, blocks, err)
		}
		frame.Readings["target"], frame.Blocks["target"] = text, blocks
		goal := &recipe.NavigateGoal{Target: recipe.TargetMapPOI, POI: "target"}
		problem, err := e.trackMapTarget(context.Background(), &frame, goal, frame.capturedAt)
		if duplicate {
			if err != nil || !strings.Contains(problem, "unambiguous") || e.nav.mapAnchor != nil || len(frame.templateProofs["target"].matches) != 2 {
				t.Fatalf("best-only reading became anchor: %q %v %+v", problem, err, e.nav.mapAnchor)
			}
			continue
		}
		if err != nil || problem != "" || e.nav.mapAnchor == nil || e.nav.mapAnchor.phaseX != .5 || !strings.Contains(frame.Readings["target"], "direct_phase 0.5,0.5") {
			t.Fatalf("integer recheck lost phase target: %q %v %+v", problem, err, e.nav.mapAnchor)
		}
		missing := samplingMapFrame(image.NewRGBA(scene.Bounds()))
		problem, err = e.trackMapTarget(context.Background(), &missing, goal, frame.capturedAt.Add(time.Second))
		if err != nil || !strings.Contains(problem, "fractional direct anchor") || e.nav.mapAnchor.tracked != 0 || len(missing.Blocks["target"]) != 0 {
			t.Fatalf("fractional anchor entered integer occlusion geometry: %q %v %+v", problem, err, e.nav.mapAnchor)
		}
	}
}

func TestHalfPixelMapCannotTrustInventedReadingOrBlocks(t *testing.T) {
	_, tmpl, box := samplingFixture(20)
	e, _ := samplingEngine(tmpl)
	frame := samplingMapFrame(image.NewRGBA(image.Rect(0, 0, 80, 60)))
	frame.Readings["target"] = "match 1.0 phase 0.5,0.5"
	frame.Blocks["target"] = []bridge.TextBlock{{X: box.Min.X, Y: box.Min.Y, W: box.Dx(), H: box.Dy(), Confidence: 1}}
	problem, err := e.trackMapTarget(context.Background(), &frame, &recipe.NavigateGoal{Target: recipe.TargetMapPOI, POI: "target"}, frame.capturedAt)
	if err != nil || !strings.Contains(problem, "unambiguous") || e.nav.mapAnchor != nil || len(frame.templateProofs["target"].matches) != 0 {
		t.Fatalf("unverified reading made anchor: %q %v %+v", problem, err, e.nav.mapAnchor)
	}
}

func TestHalfPixelIntegerPhaseStillAllowsExistingTracking(t *testing.T) {
	w := newOcclusionWorld()
	roi := w.e.Recipe.Perception.ROIs["target"]
	roi.Sampling = "half_pixel"
	w.e.Recipe.Perception.ROIs["target"] = roi
	direct := w.frame(image.Point{}, image.Pt(250, 240), true)
	if p, err := w.e.trackMapTarget(context.Background(), &direct, w.goal, w.at); p != "" || err != nil || w.e.nav.mapAnchor.phaseX != 0 || w.e.nav.mapAnchor.phaseY != 0 {
		t.Fatalf("integer anchor: %s %v %+v", p, err, w.e.nav.mapAnchor)
	}
	current := w.frame(image.Pt(-8, -3), image.Pt(298, 235), false)
	if p, err := w.e.trackMapTarget(context.Background(), &current, w.goal, w.at.Add(time.Second)); p != "" || err != nil || !strings.HasPrefix(current.Readings["target"], "tracked ") {
		t.Fatalf("integer phase tracking changed: %s %v %s", p, err, current.Readings["target"])
	}
}

func TestHalfPixelCancellationDiscardsMapProofAndInputTarget(t *testing.T) {
	scene, tmpl, _ := samplingFixture(20)
	e, roi := samplingEngine(tmpl)
	frame := samplingMapFrame(scene)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if matches, err := e.mapHalfPixelMatches(ctx, &frame, "target", roi); !errors.Is(err, context.Canceled) || len(matches) != 0 || len(frame.templateProofs) != 0 {
		t.Fatalf("cancelled scan yielded evidence: %+v %v %+v", matches, err, frame.templateProofs)
	}
}
