package maaext

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// textureMap is a world map with the corners and edges SIFT keys on:
// scattered rectangles in random colours whose red stays above 80, so no
// map pixel has the pointer's cyan.
func textureMap(w, h int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{120, 110, 90, 255}}, image.Point{}, draw.Src)
	for range w * h / 300 {
		c := color.RGBA{uint8(80 + rng.Intn(176)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
		x, y := rng.Intn(w), rng.Intn(h)
		draw.Draw(img, image.Rect(x, y, x+4+rng.Intn(24), y+4+rng.Intn(24)), &image.Uniform{c}, image.Point{}, draw.Src)
	}
	return img
}

// minimapWorld shows the simulator's patrol world as a game without HUD
// coordinates does: a north-up minimap of the world map around the player,
// averaged down to 1/scale, with the player pointer rotating over its
// centre. Key holds last as long as the keys were down (hudWorld).
type minimapWorld struct {
	*hudWorld
	world *image.RGBA
	frame node.MapFrame
	spec  node.MinimapSpec
	// hud, when set, is where the player moved the minimap; an anchored
	// spec's glyph is drawn at the circle's centre minus the offset.
	hud image.Point
}

// anchorGlyph is the HUD element that moves with the minimap: a magenta
// tile with a yellow cross, textured enough for TemplateMatch.
func anchorGlyph() *image.RGBA {
	g := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			c := color.RGBA{230, 20, 210, 255}
			if x == y || x == 15-y || x == y+1 || x+1 == 15-y {
				c = color.RGBA{250, 230, 30, 255}
			}
			g.SetRGBA(x, y, c)
		}
	}
	return g
}

func (m *minimapWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if _, _, err := m.Driver.Screencap(ctx); err != nil {
		return nil, nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{16, 23, 35, 255}}, image.Point{}, draw.Src)
	c, r, s := image.Pt(m.spec.Center[0], m.spec.Center[1]), m.spec.Radius, m.spec.Scale
	if m.hud != (image.Point{}) {
		c = m.hud
	}
	if a := m.spec.Anchor; a != nil {
		at := c.Sub(image.Pt(a.Offset[0], a.Offset[1]))
		draw.Draw(img, image.Rect(at.X, at.Y, at.X+16, at.Y+16), anchorGlyph(), image.Point{}, draw.Src)
	}
	px, py := m.frame.Pixel(m.Driver.Position.X, m.Driver.Position.Y)
	for dy := -r; dy < r; dy++ {
		for dx := -r; dx < r; dx++ {
			if dx*dx+dy*dy >= r*r {
				continue
			}
			var sum [3]int
			for _, o := range [][2]float64{{-1, -1}, {0, -1}, {1, -1}, {-1, 0}, {0, 0}, {1, 0}, {-1, 1}, {0, 1}, {1, 1}} {
				q := m.world.RGBAAt(int(math.Round(px+(float64(dx)+o[0]/3)*s)), int(math.Round(py+(float64(dy)+o[1]/3)*s)))
				sum[0], sum[1], sum[2] = sum[0]+int(q.R), sum[1]+int(q.G), sum[2]+int(q.B)
			}
			img.SetRGBA(c.X+dx, c.Y+dy, color.RGBA{uint8(sum[0] / 9), uint8(sum[1] / 9), uint8(sum[2] / 9), 255})
		}
	}
	theta := m.Driver.Heading * math.Pi / 180
	ux, uy := math.Cos(theta), -math.Sin(theta) // the frame's y is up
	for dy := -m.spec.Arrow; dy <= m.spec.Arrow; dy++ {
		for dx := -m.spec.Arrow; dx <= m.spec.Arrow; dx++ {
			// An isosceles pointer: apex 10 px ahead, base 6 px behind.
			along, across := float64(dx)*ux+float64(dy)*uy, -float64(dx)*uy+float64(dy)*ux
			if along >= -6 && along <= 10 && math.Abs(across) <= 6*(10-along)/16 {
				img.SetRGBA(c.X+dx, c.Y+dy, color.RGBA{0, 230, 255, 255})
			}
		}
	}
	return img, nil, nil
}

func minimapRecipe(t *testing.T, dir string, world *image.RGBA, frame node.MapFrame, spec node.MinimapSpec) {
	t.Helper()
	files := map[string][]byte{}
	var mapPNG bytes.Buffer
	if err := png.Encode(&mapPNG, world); err != nil {
		t.Fatal(err)
	}
	files["map/world.png"] = mapPNG.Bytes()
	files["map/frame.json"], _ = json.Marshal(frame)
	files["routes/patrol.json"], _ = json.Marshal(node.Route{ID: "patrol", Frame: frame.ID, Units: frame.Units, Waypoints: []node.RouteWaypoint{
		{ID: "cube_altamia_01", X: 24, Action: "Interact.F"},
		{ID: "cube_altamia_02", X: 42, Y: 8, Z: 4, Action: "Interact.F"},
		{ID: "ore_mithril_01", X: 58, Z: 4, Action: "Interact.F"}}})
	var images []recipe.Attachment
	if spec.Anchor != nil {
		var glyph bytes.Buffer
		if err := png.Encode(&glyph, anchorGlyph()); err != nil {
			t.Fatal(err)
		}
		files["image/"+spec.Anchor.Template] = glyph.Bytes()
		images = append(images, recipe.Attachment{ID: "image.anchor", Kind: recipe.KindImage, Path: "image/" + spec.Anchor.Template, SHA256: recipe.Hash(glyph.Bytes()), Source: "the HUD glyph"})
	}
	for name, data := range files {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pointer := node.HeadingParams{ROI: [4]int{spec.Center[0] - spec.Arrow, spec.Center[1] - spec.Arrow, 2*spec.Arrow + 1, 2*spec.Arrow + 1}, Lower: [3]int{0, 200, 220}, Upper: [3]int{60, 255, 255}}
	b := recipe.Recipe{Version: recipe.Version, Name: "minimap", Game: recipe.Game{ID: "simulator", Title: "simulator 3D world", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows}, Entry: "Patrol",
		Attachments: []recipe.Attachment{
			{ID: "sim_world", Kind: recipe.KindWorldMap, Path: "map/world.png", SHA256: recipe.Hash(files["map/world.png"]), Source: "synthetic texture"},
			{ID: frame.ID, Kind: recipe.KindMapFrame, Path: "map/frame.json", SHA256: recipe.Hash(files["map/frame.json"]), Source: "simulator units on the texture"},
			{ID: "patrol", Kind: recipe.KindRoute, Path: "routes/patrol.json", SHA256: recipe.Hash(files["routes/patrol.json"]), Source: "simulator waypoints"}},
		Nodes: []recipe.Node{
			{Name: "Patrol", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: node.Navigate, Navigate: &node.NavigateParams{
				Localizer:     node.LocalizerSpec{Kind: node.LocalizerMinimap, Minimap: &spec},
				Target:        node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "patrol"},
				Controls:      nav.Controls{YawPxPerDegree: 6, ProbeMS: 200},
				ArrivalRadius: 3.5, StuckThreshold: .6, StuckObservations: 2, MaxSteps: 120, TimeoutMS: 240000, ProgressTimeoutMS: 60000}}},
			{Name: "Interact.F", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.ClickKey, Keys: []int{70}}},
			{Name: "Read.Facing", Recognition: recipe.Recognition{Type: node.Heading, Heading: &pointer}, Action: recipe.Action{Type: recipe.DoNothing}},
		}}
	b.Attachments = append(b.Attachments, images...)
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
}

// One AliceNavigate action walks the patrol on a world map the game never
// prints coordinates for: every fix is Maa's FeatureMatch of the masked
// minimap against a block of the recipe's world_map, converted into the
// route's map frame, and the facing is AliceHeading on the pointer.
func TestMinimapLegRunsOnMaaFeatureMatch(t *testing.T) {
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: "sim_map", Scale: 1.5,
		Heading: &node.Reading{Name: "facing", Node: "Read.Facing", Kind: node.KindNumber}}
	walkMinimapPatrol(t, "minimap", spec, image.Point{})
}

// The player moved the minimap 100 px left and 90 px down: the leg finds
// the anchor glyph with Maa's TemplateMatch at its start and localizes on
// the circle where it is now. The heading reading still looks at the
// recipe's pointer, so the tracker measures the heading by walking.
func TestMinimapLegFollowsAMovedHUDOnMaa(t *testing.T) {
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: "sim_map", Scale: 1.5,
		Heading: &node.Reading{Name: "facing", Node: "Read.Facing", Kind: node.KindNumber},
		Anchor:  &node.MinimapAnchor{Template: "minimap_frame.png", Offset: [2]int{76, 76}}}
	walkMinimapPatrol(t, "minimap_anchor", spec, image.Pt(440, 200))
}

// walkMinimapPatrol runs the patrol leg through a Maa session on the
// simulator's minimap world and requires all three waypoints.
func walkMinimapPatrol(t *testing.T, name string, spec node.MinimapSpec, hud image.Point) {
	if testing.Short() {
		t.Skip("real-time navigation leg")
	}
	root := os.Getenv("ALICELOOP_TEST_EVIDENCE_DIR")
	if root == "" {
		root = t.TempDir()
	}
	run, err := evidence.Open(root, name, evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	frame := node.MapFrame{ID: "sim_map", Image: "sim_world", Units: "sim", OriginX: 220, OriginY: 300, Scale: 4, YAxis: "up"}
	world := textureMap(900, 600, 3)
	dir := filepath.Join(t.TempDir(), "recipe")
	minimapRecipe(t, dir, world, frame, spec)
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	route := []nav.Waypoint{{ID: "cube_altamia_01", X: 24}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4}, {ID: "ore_mithril_01", X: 58, Z: 4}}
	d := sim.New(route, 4)
	// A y-up map seen from above turns clockwise for the mouse moved right.
	d.Heading, d.ReverseTurns = 130, true
	game := &minimapWorld{hudWorld: &hudWorld{Driver: d, down: map[string]time.Time{}}, world: world, frame: frame, spec: spec, hud: hud}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ctrl := &DriverController{Driver: game, Ctx: ctx}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: ctrl,
		Components: &Components{Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	task, err := s.Run(ctx, loaded.Entry)
	collected, jumps, _ := d.Report()
	kinds := eventKinds(t, run.Dir)
	steps := kinds["AliceNavigate.step:ok"]
	t.Logf("collected=%d jumps=%d steps=%d in %s", collected, jumps, steps, time.Since(start).Round(time.Millisecond))
	if err != nil || !task.Success || collected != 3 {
		t.Fatalf("leg: %v %+v (controller %v)\n%s", err, task, ctrl.LastError(), eventsTail(t, run.Dir))
	}
}

// The cook's minimap probe runs the leg's localizer once through the
// workbench: with scale 0 the masked minimap, averaged down to 1/1.5 of the
// map, is found anywhere on the world map by Maa's FeatureMatch, and the
// matched box measures the scale the recipe then declares.
func TestMinimapProbeMeasuresScaleThroughTheWorkbench(t *testing.T) {
	// Maa keeps its log open for the process, so it goes to the idle log
	// directory rather than a test's temporary one.
	rt := testRuntime(t, IdleLogDir())
	frame := node.MapFrame{ID: "sim_map", Image: "sim_world", Units: "sim", OriginX: 220, OriginY: 300, Scale: 4, YAxis: "up"}
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: frame.ID, Scale: 1.5}
	world := textureMap(900, 600, 3)
	d := sim.New(nil, 4)
	d.Position, d.Heading = nav.Point{X: 31, Y: -12}, 75
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	game := &minimapWorld{hudWorld: &hudWorld{Driver: d, down: map[string]time.Time{}}, world: world, frame: frame, spec: spec}
	img, _, err := game.Screencap(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, err := OpenWorkbench(WorkbenchOptions{Runtime: rt, Custom: &DriverController{Driver: game, Ctx: ctx}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	probe := spec
	probe.Scale = 0
	m := probe.NewMinimap(world, func(detector string, count int) nav.FeatureMatcher {
		return nav.FeatureMatcherFunc(func(template, scene image.Image) ([]nav.FeatureHit, error) {
			return w.MatchFeatures(template, scene, detector, count)
		})
	})
	start := time.Now()
	fix, ok, err := m.Locate(nav.Frame{Image: img})
	if err != nil || !ok {
		t.Fatalf("no fix: %v", err)
	}
	px, py := frame.Pixel(d.Position.X, d.Position.Y)
	scale := float64(m.Match.Box.Dx()+m.Match.Box.Dy()) / 2 / float64(2*spec.Radius)
	t.Logf("fix %v (truth %.1f, %.1f), box %v, %d inliers, scale %.3f in %s", fix.Position, px, py, m.Match.Box, m.Match.Count, scale, time.Since(start).Round(time.Millisecond))
	if math.Hypot(fix.Position.X-px, fix.Position.Y-py) > 3 || math.Abs(scale-1.5) > .1 || m.Match.Count < 20 {
		t.Fatalf("fix %v box %v count %d scale %.3f; truth (%.1f, %.1f) at 1.5", fix.Position, m.Match.Box, m.Match.Count, scale, px, py)
	}
}
