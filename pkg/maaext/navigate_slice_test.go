package maaext

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// hudWorld shows the simulator's patrol world as Maa sees a real HUD: its
// position printed with a real font, in integer units of 0.1 offset by
// 1000 so OCR reads plain digits. Key holds move for the time a key was
// actually down, as a game does.
type hudWorld struct {
	*sim.Driver
	face font.Face
	mu   sync.Mutex
	down map[string]time.Time
}

func (h *hudWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	// The simulator's own capture advances its world clock (the obstacle).
	if _, _, err := h.Driver.Screencap(ctx); err != nil {
		return nil, nil, err
	}
	p := h.Driver.Position
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{16, 23, 35, 255}}, image.Point{}, draw.Src)
	d := font.Drawer{Dst: img, Src: image.NewUniform(color.RGBA{230, 240, 250, 255}), Face: h.face, Dot: fixed.P(16, 32)}
	d.DrawString(fmt.Sprintf("X %d  Y %d  Z %d", hud(p.X), hud(p.Y), hud(p.Z)))
	return img, nil, nil
}

func hud(v float64) int { return int(math.Round(v*10)) + 1000 }

func (h *hudWorld) KeyDown(ctx context.Context, key string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.down[key] = time.Now()
	return ctx.Err()
}

func (h *hudWorld) KeyUp(ctx context.Context, key string) error {
	h.mu.Lock()
	at, ok := h.down[key]
	delete(h.down, key)
	h.mu.Unlock()
	if !ok {
		return nil
	}
	return h.Driver.KeyHold(ctx, key, int(time.Since(at).Milliseconds()))
}

func patrolRecipe(t *testing.T, dir string) {
	t.Helper()
	route := node.Route{ID: "patrol", Units: "hud", Waypoints: []node.RouteWaypoint{
		{ID: "cube_altamia_01", X: 1240, Y: 1000, Z: 1000, Action: "Interact.F"},
		{ID: "cube_altamia_02", X: 1420, Y: 1080, Z: 1040, Action: "Interact.F"},
		{ID: "ore_mithril_01", X: 1580, Y: 1000, Z: 1040, Action: "Interact.F"}}}
	data, _ := json.Marshal(route)
	if err := os.MkdirAll(filepath.Join(dir, "routes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "routes", "patrol.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	coords := node.Reading{Name: "pos", Node: "Read.Coords", Kind: node.KindText}
	b := recipe.Recipe{Version: recipe.Version, Name: "patrol", Game: recipe.Game{ID: "simulator", Title: "simulator 3D world", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows}, Entry: "Patrol",
		Attachments: []recipe.Attachment{{ID: "patrol", Kind: recipe.KindRoute, Path: "routes/patrol.json", SHA256: recipe.Hash(data), Source: "simulator waypoints"}},
		Nodes: []recipe.Node{
			{Name: "Patrol", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: node.Navigate, Navigate: &node.NavigateParams{
				Localizer:     node.LocalizerSpec{Kind: node.LocalizerHUDCoords, Coords: &coords},
				Target:        node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "patrol"},
				Controls:      nav.Controls{YawPxPerDegree: 4},
				ArrivalRadius: 40, StuckThreshold: 6, StuckObservations: 2, MaxSteps: 200, TimeoutMS: 240000, ProgressTimeoutMS: 60000}}},
			{Name: "Interact.F", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.ClickKey, Keys: []int{70}}},
			// Recognition-only OCR over the exact HUD line: detection split the
			// line into two boxes and read a stray digit at the cut.
			{Name: "Read.Coords", Recognition: recipe.Recognition{Type: recipe.OCR, ROI: &[4]int{8, 8, 320, 34}, OCR: &recipe.OCRParams{OnlyRec: true}}, Action: recipe.Action{Type: recipe.DoNothing}},
		}}
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
}

// One AliceNavigate action runs the whole patrol leg while Maa's pipeline
// waits: fresh controller captures, OCR coordinates, steering input, the
// stuck jump, and each waypoint's arrival node as a sub-task.
func TestNavigateLegRunsInsideOneMaaAction(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time navigation leg")
	}
	root := os.Getenv("ALICELOOP_TEST_EVIDENCE_DIR")
	if root == "" {
		root = t.TempDir()
	}
	run, err := evidence.Open(root, "patrol", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	route := []nav.Waypoint{{ID: "cube_altamia_01", X: 24}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4}, {ID: "ore_mithril_01", X: 58, Z: 4}}
	world := &hudWorld{Driver: sim.New(route, 4), face: cjkFace(t, 22), down: map[string]time.Time{}}
	dir := filepath.Join(t.TempDir(), "recipe")
	patrolRecipe(t, dir)
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ctrl := &DriverController{Driver: world, Ctx: ctx}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: ctrl,
		Components: &Components{Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.Run(ctx, loaded.Entry)
	collected, jumps, collisions := world.Report()
	kinds := eventKinds(t, run.Dir)
	t.Logf("collected=%d jumps=%d collisions=%d steps=%d", collected, jumps, collisions, kinds["AliceNavigate.step:ok"])
	if err != nil || !task.Success || collected != 3 || jumps == 0 {
		t.Fatalf("leg: %v %+v (controller %v)\n%s", err, task, ctrl.LastError(), eventsTail(t, run.Dir))
	}
}
