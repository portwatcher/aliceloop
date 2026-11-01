package node

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// simLeg drives the simulator's 3D patrol world directly. Its OCR reads the
// frame's rendered text metadata, as the selftest does.
type simLeg struct {
	d       *sim.Driver
	driver  bridge.TargetDriver
	clock   time.Time
	reflex  func(nav.Frame) string
	arrived []string
}

func (s *simLeg) Observe(ctx context.Context, readings []Reading) (nav.Frame, time.Time, error) {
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

func (s *simLeg) Reflex(_ context.Context, f nav.Frame, _ []string) (string, error) {
	if s.reflex != nil {
		return s.reflex(f), nil
	}
	return "", nil
}

func (s *simLeg) Execute(ctx context.Context, c nav.Choice) error {
	return nav.Execute(ctx, s.driver, c)
}

func (s *simLeg) Arrive(ctx context.Context, w RouteWaypoint) error {
	s.arrived = append(s.arrived, w.ID)
	if w.Action == "" {
		return nil
	}
	return s.d.KeyTap(ctx, "F")
}

func patrol() (Route, NavigateParams) {
	route := Route{ID: "patrol", Units: "world", Waypoints: []RouteWaypoint{
		{ID: "cube_altamia_01", X: 24, Action: "Interact.F"}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4, Action: "Interact.F"}, {ID: "ore_mithril_01", X: 58, Z: 4, Action: "Interact.F"}}}
	p := NavigateParams{
		Localizer:     LocalizerSpec{Kind: LocalizerHUDCoords, Coords: &Reading{Name: "pos", Node: "Read.Coords", Kind: KindText}},
		Target:        TargetSpec{Kind: TargetRouteWaypoint, Route: "patrol"},
		ArrivalRadius: 4, StuckThreshold: .6, StuckObservations: 2, MaxSteps: 120, TimeoutMS: 60000, ProgressTimeoutMS: 30000,
	}
	return route, p
}

func newSimLeg() *simLeg {
	route, _ := patrol()
	ws := make([]nav.Waypoint, len(route.Waypoints))
	for i, w := range route.Waypoints {
		ws[i] = nav.Waypoint{ID: w.ID, X: w.X, Y: w.Y, Z: w.Z}
	}
	d := sim.New(ws, 4)
	_ = d.Connect(context.Background())
	return &simLeg{d: d, driver: d, clock: time.Unix(0, 0)}
}

func TestLegCollectsTheRouteAndRecoversFromTheObstacle(t *testing.T) {
	route, p := patrol()
	io := newSimLeg()
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil {
		t.Fatalf("leg: %v (steps %d)", err, len(got.Steps))
	}
	collected, jumps, collisions := io.d.Report()
	if collected != 3 || jumps == 0 || collisions == 0 || len(got.Reached) != 3 {
		t.Fatalf("collected=%d jumps=%d collisions=%d reached=%v", collected, jumps, collisions, got.Reached)
	}
	if len(got.Steps) > 80 {
		t.Fatalf("took %d steps", len(got.Steps))
	}
}

func TestLegRunsReflexesAndEnforcesCaps(t *testing.T) {
	route, p := patrol()
	io := newSimLeg()
	popups := 2
	io.reflex = func(nav.Frame) string {
		if popups > 0 {
			popups--
			return "Popup.Close"
		}
		return ""
	}
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil || got.Steps[0].Reflex != "Popup.Close" || got.Steps[1].Reflex != "Popup.Close" {
		t.Fatalf("reflex steps: %+v %v", got.Steps[:2], err)
	}
	p.MaxSteps = 5
	if _, err := RunLeg(context.Background(), p, route, newSimLeg(), nil); !errors.Is(err, ErrLegSteps) {
		t.Fatalf("max steps: %v", err)
	}
	route, p = patrol()
	p.ProgressTimeoutMS = 1000
	stuck := newSimLeg()
	stuck.d.ObstacleTick = 1
	stuck.driver = noJump{stuck.d}
	if _, err := RunLeg(context.Background(), p, route, stuck, nil); !errors.Is(err, ErrLegProgress) {
		t.Fatalf("progress timeout: %v", err)
	}
}

// blankLeg replaces the coordinates of the frames blank names, as a faded HUD
// or a misread line does.
type blankLeg struct {
	*simLeg
	frames int
	blank  func(n int) (string, bool)
}

func (b *blankLeg) Observe(ctx context.Context, readings []Reading) (nav.Frame, time.Time, error) {
	f, at, err := b.simLeg.Observe(ctx, readings)
	b.frames++
	if text, ok := b.blank(b.frames); ok {
		for name := range f.Readings {
			f.Readings[name] = text
		}
	}
	return f, at, err
}

// A frame without a position is a skipped observation with no input; only a
// run of them ends the leg.
func TestLegSkipsFramesWithoutAFixUpToABound(t *testing.T) {
	route, p := patrol()
	io := &blankLeg{simLeg: newSimLeg(), blank: func(n int) (string, bool) {
		switch n % 5 {
		case 0:
			return "", true
		case 1:
			return "78%", true
		}
		return "", false
	}}
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil {
		t.Fatalf("leg: %v (steps %d)", err, len(got.Steps))
	}
	collected, _, _ := io.d.Report()
	lost := 0
	for _, s := range got.Steps {
		if s.Lost {
			lost++
			if s.Command != "" || s.Miss == "" {
				t.Fatalf("lost step %+v", s)
			}
		}
	}
	if collected != 3 || lost == 0 {
		t.Fatalf("collected %d, %d lost steps", collected, lost)
	}

	route, p = patrol()
	p.MaxLost = 4
	never := &blankLeg{simLeg: newSimLeg(), blank: func(int) (string, bool) { return "", true }}
	got, err = RunLeg(context.Background(), p, route, never, nil)
	if !errors.Is(err, ErrLegLost) || len(got.Steps) != 4 {
		t.Fatalf("a run of misses: %v after %d steps", err, len(got.Steps))
	}
	for _, s := range got.Steps {
		if s.Command != "" {
			t.Fatalf("a lost frame steered: %+v", s)
		}
	}

	// A fix between the misses resets the count.
	route, p = patrol()
	p.MaxLost = 3
	broken := &blankLeg{simLeg: newSimLeg(), blank: func(n int) (string, bool) { return "", n%3 != 0 }}
	if _, err := RunLeg(context.Background(), p, route, broken, nil); err != nil {
		t.Fatalf("misses between fixes: %v", err)
	}

	route, p = patrol()
	p.MaxLost = 5001
	if err := p.Validate(); err == nil {
		t.Fatal("max_lost above its range validated")
	}
}

// noJump swallows the jump that would free the simulator's obstacle.
type noJump struct{ *sim.Driver }

func (n noJump) KeyTap(ctx context.Context, key string) error {
	if key == "SPACE" {
		return ctx.Err()
	}
	return n.Driver.KeyTap(ctx, key)
}

func TestNavigateReservedKindsReportTheGap(t *testing.T) {
	_, p := patrol()
	p.Localizer = LocalizerSpec{Kind: LocalizerMapMarker}
	if err := p.Validate(); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("map_marker: %v", err)
	}
	route, p := patrol()
	route.Waypoints[0].Move = "fly"
	if _, err := p.Waypoints(route); !errors.Is(err, ErrNotImplemented) {
		t.Fatalf("fly: %v", err)
	}
}

func TestMapFrameConvertsBothWays(t *testing.T) {
	f := MapFrame{ID: "teyvat", Image: "teyvat_map", Units: "game", OriginX: 4000, OriginY: 3000, Scale: 0.5, YAxis: "up"}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	px, py := f.Pixel(100, 200)
	if px != 4050 || py != 2900 {
		t.Fatalf("pixel %v,%v", px, py)
	}
	if x, y := f.Coordinate(px, py); x != 100 || y != 200 {
		t.Fatalf("coordinate %v,%v", x, y)
	}
	f.YAxis = "sideways"
	if err := f.Validate(); err == nil {
		t.Fatal("invalid axis accepted")
	}
}
