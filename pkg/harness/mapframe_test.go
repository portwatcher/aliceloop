package harness

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestFitMapFrame(t *testing.T) {
	down := node.MapFrame{OriginX: 220, OriginY: 300, Scale: 4, YAxis: "down"}
	var pts []FramePoint
	for _, c := range [][2]float64{{10, 5}, {-30, 40}} {
		px, py := down.Pixel(c[0], c[1])
		pts = append(pts, FramePoint{X: c[0], Y: c[1], PX: px, PY: py})
	}
	fit, err := fitMapFrame(pts, .01)
	if err != nil || fit.Frame.YAxis != "down" || math.Abs(fit.Frame.Scale-4) > 1e-9 || math.Abs(fit.Frame.OriginX-220) > 1e-9 || math.Abs(fit.Frame.OriginY-300) > 1e-9 || fit.Max > 1e-9 {
		t.Fatalf("two exact points: %+v %v", fit, err)
	}
	// A y-up frame from four landmarks off by up to a pixel.
	up := node.MapFrame{OriginX: 1024.5, OriginY: 2048, Scale: .25, YAxis: "up"}
	pts = nil
	for i, c := range [][2]float64{{-1200, 3100}, {2400, -800}, {600, 1500}, {-300, -2600}} {
		px, py := up.Pixel(c[0], c[1])
		e := []float64{.6, -.8, .3, -.5}[i]
		pts = append(pts, FramePoint{X: c[0], Y: c[1], PX: px + e, PY: py - e})
	}
	if fit, err = fitMapFrame(pts, .02); err != nil || fit.Frame.YAxis != "up" || math.Abs(fit.Frame.Scale-.25) > .001 || fit.Max > 2 || len(fit.Residuals) != 4 {
		t.Fatalf("noisy y-up points: %+v %v", fit, err)
	}
	for name, bad := range map[string][]FramePoint{
		"one point":    {{X: 1, Y: 1, PX: 5, PY: 5}},
		"same y":       {{X: 0, Y: 7, PX: 0, PY: 0}, {X: 10, Y: 7, PX: 40, PY: 0}},
		"mirrored x":   {{X: 0, Y: 0, PX: 100, PY: 0}, {X: 10, Y: 10, PX: 60, PY: 40}},
		"scales apart": {{X: 0, Y: 0, PX: 0, PY: 0}, {X: 10, Y: 10, PX: 40, PY: 30}},
	} {
		if _, err := fitMapFrame(bad, .02); err == nil {
			t.Fatalf("%s: fitted", name)
		}
	}
}

// mapRecipe is a started cook with an attached 900×600 texture registered
// as the world_map "world".
func mapRecipe(t *testing.T) (*fixture, *Build, *image.RGBA) {
	world := texture(900, 600, 3)
	src := filepath.Join(t.TempDir(), "world.png")
	writeTestPNG(t, src, world)
	a, err := Attach(src, recipe.Library{})
	if err != nil {
		t.Fatal(err)
	}
	f, b := startedWith(t, []Attachment{a})
	value := `{"id":"world","kind":"world_map","path":"attachments/world.png","source":"test"}`
	if c := call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{{Op: opPutAttachment, Value: &value}}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}}); c.Refused {
		t.Fatalf("world map: %s", c.Result)
	}
	return f, b, world
}

func writeTestPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := writePNG(path, img); err != nil {
		t.Fatal(err)
	}
}

func TestMapFrameFitWritesAMapFrame(t *testing.T) {
	_, b, _ := mapRecipe(t)
	pts := []FramePoint{{X: 0, Y: 0, PX: 220, PY: 300, Note: "call-0009 statue"}, {X: 50, Y: 25, PX: 420, PY: 200, Note: "route w2"}, {X: -40, Y: 60, PX: 60, PY: 60, Note: "route w3"}}
	c := call(t, b, "map_frame_fit", FrameFitArgs{ID: "world_frame", Image: "world", Units: "world", Points: pts, Tolerance: .01})
	if c.Refused || c.Failed || !strings.Contains(c.Result, `"y_axis":"up"`) {
		t.Fatalf("map_frame_fit: %s", c.Result)
	}
	l, err := recipe.Load(b.S.RecipeDir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := l.MapFrame("world_frame")
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if err != nil || f.Image != "world" || !near(f.Scale, 4) || !near(f.OriginX, 220) || !near(f.OriginY, 300) || f.YAxis != "up" {
		t.Fatalf("frame %+v %v", f, err)
	}
	for _, bad := range []FrameFitArgs{
		{ID: "f2", Image: "nope", Units: "world", Points: pts, Tolerance: .01},
		{ID: "f2", Image: "world", Units: "world", Points: []FramePoint{pts[0], {X: 9, Y: 9, PX: 5000, PY: 5}}, Tolerance: .01},
		{ID: "world", Image: "world", Units: "world", Points: pts, Tolerance: .01},
	} {
		if c := call(t, b, "map_frame_fit", bad); !c.Refused {
			t.Fatalf("%+v: %s", bad, c.Result)
		}
	}
	// An attached file is never overwritten by a fit of the same name.
	os.WriteFile(filepath.Join(b.S.RecipeDir, "attachments", "patrol.json"), []byte(`{}`), 0o644)
	if c := call(t, b, "map_frame_fit", FrameFitArgs{ID: "patrol", Image: "world", Units: "world", Points: pts, Tolerance: .01}); !c.Refused || !strings.Contains(c.Result, "another file") {
		t.Fatalf("overwrote an attached file: %s", c.Result)
	}
}

// truthMatcher stands in for Maa's FeatureMatch: it checks the template is
// the masked minimap and answers the box where the test placed the player.
func truthMatcher(t *testing.T, box image.Rectangle, count int, calls *int) func(template, scene image.Image, _ string, _ int) ([]nav.FeatureHit, error) {
	green := color.RGBAModel.Convert(color.RGBA{G: 255, A: 255})
	return func(template, scene image.Image, _ string, _ int) ([]nav.FeatureHit, error) {
		*calls++
		r := template.Bounds().Dx() / 2
		if color.RGBAModel.Convert(template.At(0, 0)) != green || color.RGBAModel.Convert(template.At(r, r)) != green {
			t.Error("the template is not the masked minimap")
		}
		if !box.In(scene.Bounds()) {
			return nil, nil
		}
		return []nav.FeatureHit{{Box: box, Count: count}}, nil
	}
}

func TestMinimapProbeMeasuresTheMinimap(t *testing.T) {
	f, b, _ := mapRecipe(t)
	pts := []FramePoint{{X: 0, Y: 0, PX: 0, PY: 0}, {X: 100, Y: 100, PX: 100, PY: 100}}
	if c := call(t, b, "map_frame_fit", FrameFitArgs{ID: "frame", Image: "world", Units: "px", Points: pts, Tolerance: .01}); c.Refused {
		t.Fatalf("fit: %s", c.Result)
	}
	shot := call(t, b, "screenshot", Empty{})
	var live struct{ Image string }
	json.Unmarshal([]byte(shot.Result), &live)
	// The player stands at map pixel (400, 250); the minimap (radius 60)
	// covers 180 map pixels, a scale of 1.5.
	calls := 0
	f.fake.features = truthMatcher(t, image.Rect(310, 160, 490, 340), 42, &calls)
	spec := `{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":0}`
	c := call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: spec})
	var got struct {
		Hit      bool
		MapPX    [2]float64 `json:"map_px"`
		Position [2]float64
		Inliers  int
		Scale    float64
		Measured string
	}
	if err := json.Unmarshal([]byte(c.Result), &got); err != nil || !got.Hit || got.MapPX != [2]float64{400, 250} || got.Position != [2]float64{400, 250} ||
		got.Inliers != 42 || got.Scale != 1.5 || got.Measured == "" || calls != 1 {
		t.Fatalf("probe: %s (%d calls)", c.Result, calls)
	}
	if b.S.Measurements.Rects["480,50,120,120"] != c.Evidence() {
		t.Fatalf("the square is not measured: %v", b.S.Measurements.Rects)
	}
	// Near a previous fix the block around it is searched first; the fake
	// answers in map pixels only for the whole map, so the probe falls back.
	near := [2]float64{400, 250}
	scaled := `{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":1.5}`
	if c = call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: scaled, Near: &near}); !strings.Contains(c.Result, `"hit":true`) || !strings.Contains(c.Result, `"searches":2`) {
		t.Fatalf("near a previous fix: %s", c.Result)
	}
	if c = call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: spec, Near: &near}); !c.Refused {
		t.Fatalf("near without a scale: %s", c.Result)
	}
	// With the measured scale, a box of another size and too few inliers
	// both miss, and the candidates say why.
	f.fake.features = truthMatcher(t, image.Rect(310, 160, 490, 340), 8, &calls)
	c = call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: `{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":1.5,"min_inliers":20}`})
	if !strings.Contains(c.Result, `"hit":false`) || !strings.Contains(c.Result, `"count":8`) {
		t.Fatalf("too few inliers: %s", c.Result)
	}
	for _, bad := range []string{
		`{"center":[540,110],"radius":60,"arrow":12,"frame":"world","scale":1.5}`,
		`{"center":[620,110],"radius":60,"arrow":12,"frame":"frame","scale":1.5}`,
		`{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":0,"block":400}`,
		`{"center":[540,110],"radius":60,"frame":"frame","scale":1.5,"extra":1}`,
	} {
		if c := call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: bad}); !c.Refused {
			t.Fatalf("%s: %s", bad, c.Result)
		}
	}
}

// A probe on a reference image hits but measures nothing: the minimap
// node still needs a live measurement or an assumption.
func TestMinimapProbeOnAReferenceImageMeasuresNothing(t *testing.T) {
	f, b, _ := mapRecipe(t)
	if c := call(t, b, "map_frame_fit", FrameFitArgs{ID: "frame", Image: "world", Units: "px", Points: []FramePoint{{PX: 0, PY: 0}, {X: 10, Y: 10, PX: 10, PY: 10}}, Tolerance: .01}); c.Refused {
		t.Fatalf("fit: %s", c.Result)
	}
	info, err := b.images.add(image.NewRGBA(image.Rect(0, 0, 640, 360)), "attach:shot.png", false)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	f.fake.features = truthMatcher(t, image.Rect(310, 160, 490, 340), 42, &calls)
	c := call(t, b, "minimap_probe", ProbeArgs{Image: info.ID, Minimap: `{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":1.5}`})
	if !strings.Contains(c.Result, `"hit":true`) || strings.Contains(c.Result, "measured") {
		t.Fatalf("probe on a reference image: %s", c.Result)
	}
	if b.S.Measurements.Rects["480,50,120,120"] != "" {
		t.Fatal("a reference image measured the square")
	}
}

// anchorFake answers the minimap anchor's TemplateMatch with box.
type anchorFake struct {
	*fakeBackend
	box [4]int
}

func (a *anchorFake) Recognize(ctx context.Context, img image.Image, r recipe.Recognition) (Recognized, error) {
	if r.Type == recipe.TemplateMatch {
		return Recognized{Hit: true, Hits: []Hit{{Box: a.box, Score: .95}}}, nil
	}
	return a.fakeBackend.Recognize(ctx, img, r)
}

// The probe matches the anchor as the leg does at its start and probes the
// circle where the anchor puts it; with the anchor cropped and the square
// probed on live frames, the leg's node needs no assumption.
func TestMinimapProbeFollowsTheAnchor(t *testing.T) {
	f, b, _ := mapRecipe(t)
	if c := call(t, b, "map_frame_fit", FrameFitArgs{ID: "frame", Image: "world", Units: "px", Points: []FramePoint{{PX: 0, PY: 0}, {X: 100, Y: 100, PX: 100, PY: 100}}, Tolerance: .01}); c.Refused {
		t.Fatalf("fit: %s", c.Result)
	}
	var live struct{ Image string }
	json.Unmarshal([]byte(call(t, b, "screenshot", Empty{}).Result), &live)
	if c := call(t, b, "crop_template", CropArgs{Image: live.Image, Rect: [4]int{400, 20, 30, 30}, Name: "minimap_frame"}); c.Refused || c.Failed {
		t.Fatalf("crop: %s", c.Result)
	}
	calls := 0
	f.fake.features = truthMatcher(t, image.Rect(310, 160, 490, 340), 42, &calls)
	fake := &anchorFake{fakeBackend: f.fake, box: [4]int{400, 20, 30, 30}}
	b.backend = fake
	spec := `{"center":[540,110],"radius":60,"arrow":12,"frame":"frame","scale":1.5,"anchor":{"template":"minimap_frame.png","offset":[140,90]}}`
	c := call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: spec})
	if !strings.Contains(c.Result, `"hit":true`) || !strings.Contains(c.Result, `"center":[540,110]`) || b.S.Measurements.Rects["480,50,120,120"] == "" {
		t.Fatalf("anchored probe: %s", c.Result)
	}
	// The HUD moved: the anchor puts the probed circle 100 px left, 40 down.
	fake.box = [4]int{300, 60, 30, 30}
	if c = call(t, b, "minimap_probe", ProbeArgs{Image: live.Image, Minimap: spec}); !strings.Contains(c.Result, `"center":[440,150]`) || !strings.Contains(c.Result, `"square":[380,90,120,120]`) {
		t.Fatalf("a moved anchor: %s", c.Result)
	}
	os.WriteFile(filepath.Join(b.S.RecipeDir, "attachments", "r.json"), []byte(`{"id":"r","frame":"frame","waypoints":[{"id":"a","x":1,"y":2}]}`), 0o644)
	route := `{"id":"r","kind":"route","path":"attachments/r.json","source":"test"}`
	walk := `{"name":"Walk","recognition":{"type":"DirectHit"},"action":{"type":"AliceNavigate","navigate":{"localizer":{"kind":"minimap","minimap":` + spec +
		`},"target":{"kind":"route_waypoint","route":"r"},"arrival_radius":2,"max_steps":10,"timeout_ms":1000}}}`
	c = call(t, b, "recipe_patch", PatchArgs{Ops: []PatchOp{{Op: opPutAttachment, Value: &route}, {Op: opPutNode, Value: &walk}}, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}})
	if c.Refused || c.Failed {
		t.Fatalf("the anchored leg's node: %s", c.Result)
	}
	if _, err := recipe.Load(b.S.RecipeDir); err != nil {
		t.Fatal(err)
	}
}
