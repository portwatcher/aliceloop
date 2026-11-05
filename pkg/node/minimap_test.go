package node

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// worldMap is smooth value noise, so a minimap drawn from it at another
// scale still matches by colour difference. Red stays above 80, so no map
// pixel has the pointer's cyan.
func worldMap(w, h int, seed int64) *image.RGBA {
	const cell = 10
	rng := rand.New(rand.NewSource(seed))
	gw, gh := w/cell+2, h/cell+2
	grid := make([][3]float64, gw*gh)
	for i := range grid {
		grid[i] = [3]float64{80 + rng.Float64()*175, rng.Float64() * 255, rng.Float64() * 255}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			gx, gy := float64(x)/cell, float64(y)/cell
			ix, iy := int(gx), int(gy)
			fx, fy := gx-float64(ix), gy-float64(iy)
			var c [3]uint8
			for k := range 3 {
				a := grid[iy*gw+ix][k]*(1-fx) + grid[iy*gw+ix+1][k]*fx
				b := grid[(iy+1)*gw+ix][k]*(1-fx) + grid[(iy+1)*gw+ix+1][k]*fx
				c[k] = uint8(a*(1-fy) + b*fy)
			}
			img.SetRGBA(x, y, color.RGBA{c[0], c[1], c[2], 255})
		}
	}
	return img
}

var (
	pointerCyan = color.RGBA{0, 230, 255, 255}
	maskGreen   = color.RGBA{G: 255, A: 255}
)

// pixelMatcher stands in for Maa FeatureMatch: it slides the template, at
// the minimap's scale, over the placements inside the scene, coarsely and
// then around the best, and boxes the best one when its mean colour
// difference is small.
type pixelMatcher struct {
	scale      float64
	scenes     []image.Rectangle
	detector   string
	minInliers int
}

func (m *pixelMatcher) MatchFeatures(tmpl, scene image.Image) ([]nav.FeatureHit, error) {
	t, sc := tmpl.(*image.RGBA), scene.(*image.RGBA)
	m.scenes = append(m.scenes, sc.Bounds())
	side := int(math.Round(float64(t.Bounds().Dx()) * m.scale))
	type sample struct {
		dx, dy int
		c      color.RGBA
	}
	var pts []sample
	for y := 0; y < t.Bounds().Dy(); y += 2 {
		for x := 0; x < t.Bounds().Dx(); x += 2 {
			if c := t.RGBAAt(x, y); c != maskGreen {
				pts = append(pts, sample{int(float64(x) * m.scale), int(float64(y) * m.scale), c})
			}
		}
	}
	search := func(area image.Rectangle, step int, pts []sample) (float64, image.Point) {
		best, at := math.Inf(1), image.Point{}
		area = area.Intersect(image.Rect(0, 0, sc.Bounds().Dx()-side+1, sc.Bounds().Dy()-side+1))
		for oy := area.Min.Y; oy < area.Max.Y; oy += step {
			for ox := area.Min.X; ox < area.Max.X; ox += step {
				sum := 0.0
				for _, p := range pts {
					c := sc.RGBAAt(ox+p.dx, oy+p.dy)
					sum += math.Abs(float64(p.c.R)-float64(c.R)) + math.Abs(float64(p.c.G)-float64(c.G)) + math.Abs(float64(p.c.B)-float64(c.B))
					if sum >= best {
						break
					}
				}
				if sum < best {
					best, at = sum, image.Pt(ox, oy)
				}
			}
		}
		return best, at
	}
	var sparse []sample
	for i := 0; i < len(pts); i += 4 {
		sparse = append(sparse, pts[i])
	}
	_, near := search(sc.Bounds(), 3, sparse)
	best, at := search(image.Rectangle{Min: near.Sub(image.Pt(3, 3)), Max: near.Add(image.Pt(4, 4))}, 1, pts)
	if len(pts) == 0 || best/float64(len(pts)) >= 30 {
		return nil, nil
	}
	return []nav.FeatureHit{{Box: image.Rect(at.X, at.Y, at.X+side, at.Y+side), Count: 40}}, nil
}

// minimapLeg is the simulator's world seen through a north-up minimap: each
// frame shows the world map around the player at 1/scale with the pointer
// drawn over the centre, and a heading reading is AliceHeading's own Read
// on that pointer.
type minimapLeg struct {
	d        *sim.Driver
	world    *image.RGBA
	frame    MapFrame
	spec     MinimapSpec
	pointer  HeadingParams
	matcher  *pixelMatcher
	clock    time.Time
	frames   int
	hidden   func(frame int) bool
	commands int
	arrived  []string
	// hud, when set, is where the player put the minimap on each frame
	// (minimap_anchor_test.go); otherwise it is the recipe's centre.
	hud     func(frame int) image.Point
	anchors int
}

func (m *minimapLeg) Observe(ctx context.Context, readings []Reading) (nav.Frame, time.Time, error) {
	// The simulator's own capture advances its world clock (the obstacle).
	if _, _, err := m.d.Screencap(ctx); err != nil {
		return nav.Frame{}, time.Time{}, err
	}
	m.frames++
	img := m.render(m.hidden != nil && m.hidden(m.frames))
	f := nav.Frame{Image: img, Readings: map[string]string{}}
	for _, r := range readings {
		f.Readings[r.Name] = ""
		if h, ok := m.pointer.Read(img); ok {
			f.Readings[r.Name] = strconv.Itoa(h.Degrees)
		}
	}
	m.clock = m.clock.Add(500 * time.Millisecond)
	return f, m.clock, nil
}

func (m *minimapLeg) render(hidden bool) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for i := range img.Pix {
		img.Pix[i] = 30
	}
	c, r := image.Pt(m.spec.Center[0], m.spec.Center[1]), m.spec.Radius
	if m.hud != nil {
		c = m.hud(m.frames)
		drawAnchor(img, c)
	}
	px, py := m.frame.Pixel(m.d.Position.X, m.d.Position.Y)
	for dy := -r; dy < r; dy++ {
		for dx := -r; dx < r; dx++ {
			if dx*dx+dy*dy >= r*r {
				continue
			}
			col := color.RGBA{60, 60, 60, 255}
			if !hidden {
				col = m.world.RGBAAt(int(math.Round(px+float64(dx)*m.spec.Scale)), int(math.Round(py+float64(dy)*m.spec.Scale)))
			}
			img.SetRGBA(c.X+dx, c.Y+dy, col)
		}
	}
	// The pointer: an isosceles triangle along the facing in map pixels.
	theta := m.d.Heading * math.Pi / 180
	ux, uy := math.Cos(theta), math.Sin(theta)
	if m.frame.YAxis == "up" {
		uy = -uy
	}
	ax, ay := 8*ux, 8*uy
	b1x, b1y := -5*ux-5*uy, -5*uy+5*ux
	b2x, b2y := -5*ux+5*uy, -5*uy-5*ux
	for dy := -m.spec.Arrow; dy <= m.spec.Arrow; dy++ {
		for dx := -m.spec.Arrow; dx <= m.spec.Arrow; dx++ {
			if inTriangleF(float64(dx), float64(dy), ax, ay, b1x, b1y, b2x, b2y) {
				img.SetRGBA(c.X+dx, c.Y+dy, pointerCyan)
			}
		}
	}
	return img
}

func inTriangleF(x, y, x1, y1, x2, y2, x3, y3 float64) bool {
	d1 := (x-x2)*(y1-y2) - (x1-x2)*(y-y2)
	d2 := (x-x3)*(y2-y3) - (x2-x3)*(y-y3)
	d3 := (x-x1)*(y3-y1) - (x3-x1)*(y-y1)
	return !((d1 < 0 || d2 < 0 || d3 < 0) && (d1 > 0 || d2 > 0 || d3 > 0))
}

func (m *minimapLeg) Reflex(context.Context, nav.Frame, []string) (string, error) { return "", nil }

func (m *minimapLeg) Execute(ctx context.Context, c nav.Choice) error {
	m.commands++
	return nav.Execute(ctx, m.d, c)
}

func (m *minimapLeg) Arrive(ctx context.Context, w RouteWaypoint) error {
	m.arrived = append(m.arrived, w.ID)
	return m.d.KeyTap(ctx, "F")
}

func (m *minimapLeg) MapFrame(id string) (MapFrame, error) {
	if id != m.frame.ID {
		return MapFrame{}, fmt.Errorf("no map frame %s", id)
	}
	return m.frame, nil
}

func (m *minimapLeg) WorldMap(id string) (image.Image, error) {
	if id != m.frame.Image {
		return nil, fmt.Errorf("no world map %s", id)
	}
	return m.world, nil
}

func (m *minimapLeg) FeatureMatcher(detector string, minInliers int) nav.FeatureMatcher {
	m.matcher.detector, m.matcher.minInliers = detector, minInliers
	return m.matcher
}

// minimapPatrol is the simulator's patrol on a world map drawn in a frame
// with y up or down. A physical camera turns clockwise, seen from above, for
// the mouse moved right: in the simulator's coordinates that lowers the
// heading of a y-up frame, so its turns are reversed there.
func minimapPatrol(yAxis string, heading bool) (Route, NavigateParams, *minimapLeg) {
	frame := MapFrame{ID: "sim_map", Image: "sim_world", Units: "sim", OriginX: 100, OriginY: 130, Scale: 2, YAxis: yAxis}
	route := Route{ID: "patrol", Frame: frame.ID, Units: "sim", Waypoints: []RouteWaypoint{
		{ID: "cube_altamia_01", X: 24, Action: "Interact.F"}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4, Action: "Interact.F"}, {ID: "ore_mithril_01", X: 58, Z: 4, Action: "Interact.F"}}}
	spec := MinimapSpec{Center: [2]int{250, 60}, Radius: 24, Arrow: 9, Frame: frame.ID, Scale: 1.5}
	if heading {
		spec.Heading = &Reading{Name: "facing", Node: "Read.Facing", Kind: KindNumber}
	}
	p := NavigateParams{
		Localizer:     LocalizerSpec{Kind: LocalizerMinimap, Minimap: &spec},
		Target:        TargetSpec{Kind: TargetRouteWaypoint, Route: "patrol"},
		ArrivalRadius: 3.5, StuckThreshold: .6, StuckObservations: 2, MaxSteps: 120, TimeoutMS: 60000, ProgressTimeoutMS: 30000,
	}
	ws := make([]nav.Waypoint, len(route.Waypoints))
	for i, w := range route.Waypoints {
		ws[i] = nav.Waypoint{ID: w.ID, X: w.X, Y: w.Y, Z: w.Z}
	}
	d := sim.New(ws, 4)
	d.Heading, d.ReverseTurns = 130, yAxis == "up"
	_ = d.Connect(context.Background())
	pointer := HeadingParams{ROI: [4]int{spec.Center[0] - spec.Arrow, spec.Center[1] - spec.Arrow, 2*spec.Arrow + 1, 2*spec.Arrow + 1}, Lower: [3]int{0, 200, 220}, Upper: [3]int{60, 255, 255}}
	io := &minimapLeg{d: d, world: worldMap(360, 260, 7), frame: frame, spec: spec, pointer: pointer, matcher: &pixelMatcher{scale: spec.Scale}, clock: time.Unix(0, 0)}
	return route, p, io
}

func TestMinimapLegReachesTheRouteInFrameUnits(t *testing.T) {
	for _, tc := range []struct {
		yAxis   string
		heading bool
	}{{"up", true}, {"down", true}, {"up", false}} {
		t.Run(fmt.Sprintf("y_%s_heading_%v", tc.yAxis, tc.heading), func(t *testing.T) {
			route, p, io := minimapPatrol(tc.yAxis, tc.heading)
			var steps []LegStep
			got, err := RunLeg(context.Background(), p, route, io, func(s LegStep) { steps = append(steps, s) })
			if err != nil {
				t.Fatalf("leg: %v (steps %d)", err, len(got.Steps))
			}
			// The simulator collects within its radius of its own
			// coordinates, so arrival in frame coordinates is the
			// conversion's proof; the waypoints' z (4) is ignored.
			collected, jumps, _ := io.d.Report()
			if collected != 3 || len(got.Reached) != 3 || jumps == 0 {
				t.Fatalf("collected=%d reached=%v jumps=%d", collected, got.Reached, jumps)
			}
			if len(got.Steps) > 60 {
				t.Fatalf("took %d steps", len(got.Steps))
			}
			first := steps[0]
			if !first.Known || first.Lost {
				t.Fatalf("first step %+v", first)
			}
			if tc.heading && math.Abs(nav.NormalizeDegrees(first.Heading-130)) > 6 {
				t.Fatalf("first heading %.1f, want the pointer's 130", first.Heading)
			}
			if !tc.heading && first.Command != "move_forward_probe" {
				t.Fatalf("without a heading reading the leg must probe first: %+v", first)
			}
			if io.matcher.detector != "SIFT" || io.matcher.minInliers != 20 {
				t.Fatalf("matcher asked with %s/%d, want the defaults", io.matcher.detector, io.matcher.minInliers)
			}
			if s := io.matcher.scenes; s[0].Dx() != 360 || s[1].Dx() != 144 {
				t.Fatalf("searched %v: want the whole map first, then a default block of 144", s[:2])
			}
		})
	}
}

func TestMinimapLegReportsTheFramesUnits(t *testing.T) {
	route, p, io := minimapPatrol("up", true)
	loc, err := p.localization(context.Background(), route, io)
	if err != nil {
		t.Fatal(err)
	}
	v := legView(nav.NewTracker(nav.TrackerConfig{}, 4), nav.Point{}, "w", 2, 0, loc)
	if v.Status.Localizer != LocalizerMinimap || v.Status.Units != "sim" || !loc.planar || loc.chirality != -1 || len(loc.readings) != 1 {
		t.Fatalf("status %+v localization %+v", v.Status, loc)
	}
}

func TestMinimapLegSendsNoInputWhileLost(t *testing.T) {
	route, p, io := minimapPatrol("up", true)
	io.hidden = func(n int) bool { return n >= 4 && n <= 6 }
	got, err := RunLeg(context.Background(), p, route, io, nil)
	if err != nil {
		t.Fatalf("leg: %v", err)
	}
	lost, commanded := 0, 0
	for _, s := range got.Steps {
		if s.Lost {
			lost++
			if s.Command != "" {
				t.Fatalf("a lost frame steered: %+v", s)
			}
		}
		if s.Command != "" {
			commanded++
		}
	}
	if lost != 3 || commanded != io.commands || len(got.Reached) != 3 {
		t.Fatalf("lost=%d commanded=%d executed=%d reached=%v", lost, commanded, io.commands, got.Reached)
	}

	// Never found: the caps end the leg without a single blind input.
	route, p, io = minimapPatrol("up", true)
	io.hidden = func(int) bool { return true }
	p.MaxSteps = 5
	if _, err := RunLeg(context.Background(), p, route, io, nil); !errors.Is(err, ErrLegSteps) || io.commands != 0 {
		t.Fatalf("lost leg: %v after %d inputs", err, io.commands)
	}
}

func TestMinimapLegRefusesWhatItCannotRun(t *testing.T) {
	route, p, io := minimapPatrol("up", true)
	route.Frame = "other"
	if _, err := RunLeg(context.Background(), p, route, io, nil); err == nil || !strings.Contains(err.Error(), "frame") {
		t.Fatalf("route in another frame: %v", err)
	}
	route, p, _ = minimapPatrol("up", true)
	if _, err := RunLeg(context.Background(), p, route, newSimLeg(), nil); err == nil || !strings.Contains(err.Error(), "world map") {
		t.Fatalf("an io without maps: %v", err)
	}
}

func TestMinimapSpecValidates(t *testing.T) {
	_, p, _ := minimapPatrol("up", true)
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	good := *p.Localizer.Minimap
	for name, edit := range map[string]func(*MinimapSpec){
		"tiny radius":     func(s *MinimapSpec) { s.Radius = 4 },
		"arrow too large": func(s *MinimapSpec) { s.Arrow = s.Radius },
		"negative centre": func(s *MinimapSpec) { s.Center[0] = -1 },
		"no frame":        func(s *MinimapSpec) { s.Frame = "" },
		"no scale":        func(s *MinimapSpec) { s.Scale = 0 },
		"NaN scale":       func(s *MinimapSpec) { s.Scale = math.NaN() },
		"small block":     func(s *MinimapSpec) { s.Block = 70 },
		"few inliers":     func(s *MinimapSpec) { s.MinInliers = 3 },
		"detector":        func(s *MinimapSpec) { s.Detector = "SURF" },
		"text heading":    func(s *MinimapSpec) { s.Heading.Kind = KindText },
	} {
		s := good
		h := *good.Heading
		s.Heading = &h
		edit(&s)
		if err := s.Validate(); err == nil {
			t.Errorf("%s validated", name)
		}
	}
	ok := good
	ok.Block, ok.MinInliers, ok.Detector = 72, 4, "ORB"
	if err := ok.Validate(); err != nil {
		t.Fatalf("the footprint as a block: %v", err)
	}
	for name, l := range map[string]LocalizerSpec{
		"minimap without block":   {Kind: LocalizerMinimap},
		"minimap with coords":     {Kind: LocalizerMinimap, Minimap: &good, Coords: &Reading{Name: "pos", Node: "Read.Coords", Kind: KindText}},
		"hud_coords with minimap": {Kind: LocalizerHUDCoords, Minimap: &good, Coords: &Reading{Name: "pos", Node: "Read.Coords", Kind: KindText}},
	} {
		q := p
		q.Localizer = l
		if err := q.Validate(); err == nil || errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMapFrameHeadingFromClockwiseDegrees(t *testing.T) {
	for _, tc := range []struct {
		axis      string
		cw, angle float64
	}{{"up", 0, 90}, {"up", 90, 0}, {"up", 180, -90}, {"up", 225, -135}, {"down", 0, -90}, {"down", 90, 0}, {"down", 180, 90}, {"down", 270, 180}} {
		f := MapFrame{YAxis: tc.axis}
		if got := f.Heading(tc.cw); math.Abs(nav.NormalizeDegrees(got-tc.angle)) > 1e-9 {
			t.Errorf("%s %v°: got %v, want %v", tc.axis, tc.cw, got, tc.angle)
		}
	}
}
