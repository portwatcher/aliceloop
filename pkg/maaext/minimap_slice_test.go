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
}

func (m *minimapWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if _, _, err := m.Driver.Screencap(ctx); err != nil {
		return nil, nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{16, 23, 35, 255}}, image.Point{}, draw.Src)
	c, r, s := image.Pt(m.spec.Center[0], m.spec.Center[1]), m.spec.Radius, m.spec.Scale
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
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
}

// One AliceNavigate action walks the patrol on a world map the game never
// prints coordinates for: every fix is Maa's FeatureMatch of the masked
// minimap against a block of the recipe's world_map, converted into the
// route's map frame, and the facing is AliceHeading on the pointer.
func TestMinimapLegRunsOnMaaFeatureMatch(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time navigation leg")
	}
	root := os.Getenv("ALICELOOP_TEST_EVIDENCE_DIR")
	if root == "" {
		root = t.TempDir()
	}
	run, err := evidence.Open(root, "minimap", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	frame := node.MapFrame{ID: "sim_map", Image: "sim_world", Units: "sim", OriginX: 220, OriginY: 300, Scale: 4, YAxis: "up"}
	spec := node.MinimapSpec{Center: [2]int{540, 110}, Radius: 60, Arrow: 12, Frame: frame.ID, Scale: 1.5,
		Heading: &node.Reading{Name: "facing", Node: "Read.Facing", Kind: node.KindNumber}}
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
	game := &minimapWorld{hudWorld: &hudWorld{Driver: d, down: map[string]time.Time{}}, world: world, frame: frame, spec: spec}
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
