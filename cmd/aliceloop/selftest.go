package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// selftest runs the checks that need neither Maa, a device nor an API key:
// a closed-loop navigation leg in the simulator, the menu chain's
// validation and pipeline generation, and the example directories found
// under examples/ (or the directories given). Any failure is an error, so
// the command exits nonzero.
func selftest(ctx context.Context, out io.Writer, dirs []string) error {
	var failed []error
	check := func(name string, err error) {
		status := "PASS"
		if err != nil {
			status = "FAIL " + err.Error()
			failed = append(failed, fmt.Errorf("%s: %w", name, err))
		}
		fmt.Fprintf(out, "%-28s %s\n", name, status)
	}
	check("navigation leg (simulator)", simulatedLeg(ctx))
	check("menu chain pipeline", menuChain())
	if len(dirs) == 0 {
		manifests, _ := filepath.Glob(filepath.Join("examples", "*", bundle.ManifestFile))
		for _, m := range manifests {
			dirs = append(dirs, filepath.Dir(m))
		}
		if len(dirs) == 0 {
			fmt.Fprintln(out, "examples                     SKIP (none under ./examples; pass directories to check them)")
		}
	}
	for _, dir := range dirs {
		_, err := bundle.Load(dir)
		check(filepath.Base(dir), err)
	}
	return errors.Join(failed...)
}

// simulatedLeg drives the simulator's 3D patrol: three waypoints to collect
// and an obstacle the steering has to jump around.
func simulatedLeg(ctx context.Context) error {
	route := node.Route{ID: "patrol", Units: "world", Waypoints: []node.RouteWaypoint{
		{ID: "cube_altamia_01", X: 24, Action: "Interact.F"}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4, Action: "Interact.F"}, {ID: "ore_mithril_01", X: 58, Z: 4, Action: "Interact.F"}}}
	p := node.NavigateParams{
		Localizer:     node.LocalizerSpec{Kind: node.LocalizerHUDCoords, Coords: &node.Reading{Name: "pos", Node: "Read.Coords", Kind: node.KindText}},
		Target:        node.TargetSpec{Kind: node.TargetRouteWaypoint, Route: "patrol"},
		ArrivalRadius: 4, StuckThreshold: .6, StuckObservations: 2, MaxSteps: 120, TimeoutMS: 60000, ProgressTimeoutMS: 30000,
	}
	ws := make([]recipe.Waypoint, len(route.Waypoints))
	for i, w := range route.Waypoints {
		ws[i] = recipe.Waypoint{ID: w.ID, X: w.X, Y: w.Y, Z: w.Z}
	}
	d := sim.New(ws, 4)
	if err := d.Connect(ctx); err != nil {
		return err
	}
	defer d.Close()
	got, err := node.RunLeg(ctx, p, route, &simLeg{d: d, clock: time.Unix(0, 0)}, nil)
	if err != nil {
		return err
	}
	collected, jumps, _ := d.Report()
	if collected != len(route.Waypoints) || jumps == 0 {
		return fmt.Errorf("collected %d of %d waypoints with %d jumps in %d steps", collected, len(route.Waypoints), jumps, len(got.Steps))
	}
	return nil
}

// simLeg is the leg's IO over the simulator: its OCR reads the frame's
// rendered text, and each observation advances a simulated clock.
type simLeg struct {
	d     *sim.Driver
	clock time.Time
}

func (s *simLeg) Observe(ctx context.Context, readings []node.Reading) (nav.Frame, time.Time, error) {
	img, _, err := s.d.Screencap(ctx)
	if err != nil {
		return nav.Frame{}, time.Time{}, err
	}
	f := nav.Frame{Image: img, Readings: map[string]string{}, Blocks: map[string][]bridge.TextBlock{}}
	for _, r := range readings {
		text, blocks, err := s.d.RecognizeROI(ctx, img, [4]float64{0, 0, 1, .15}, "ocr_coords")
		if err != nil {
			return f, time.Time{}, err
		}
		f.Readings[r.Name], f.Blocks[r.Name] = text, blocks
	}
	s.clock = s.clock.Add(500 * time.Millisecond)
	return f, s.clock, nil
}

func (s *simLeg) Reflex(context.Context, nav.Frame, []string) (string, error) { return "", nil }

func (s *simLeg) Execute(ctx context.Context, c recipe.Choice) error {
	return nav.Execute(ctx, s.d, c)
}

func (s *simLeg) Arrive(ctx context.Context, w node.RouteWaypoint) error {
	if w.Action == "" {
		return nil
	}
	return s.d.KeyTap(ctx, "F")
}

// menuChain validates the built-in menu chain and generates its pipeline.
func menuChain() error {
	b := bundle.MenuChain()
	if err := b.Validate(); err != nil {
		return err
	}
	raw, err := b.MaaPipeline()
	if err != nil {
		return err
	}
	var pipeline map[string]json.RawMessage
	if err := json.Unmarshal(raw, &pipeline); err != nil {
		return err
	}
	if len(pipeline) < len(b.Nodes) {
		return fmt.Errorf("pipeline has %d of %d nodes", len(pipeline), len(b.Nodes))
	}
	return nil
}
