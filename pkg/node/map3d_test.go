package node

import (
	"context"
	"errors"
	"image"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// swimWorld is a camera in a 3D route map that moves where it looks: the
// mouse turns its yaw and pitch at gains the leg does not know, the forward
// key moves it along its view. It is the leg's controller and the model
// service at once.
type swimWorld struct {
	pos            [3]float64 // map frame: +Y up, -Z along the route, +X right
	yaw, pitch     float64    // degrees: right of -Z, above the horizon
	yawPx, pitchPx float64    // true mouse pixels per degree
	invert         bool       // the game inverts the mouse's pitch
	ground         bool       // walking: forward stays level whatever the pitch
	speed          float64    // map units per millisecond of forward
	fixes, inputs  int
	uncertain      int  // the next fixes are uncertain
	held           bool // forward is down across observations
	releases       int
	uncertainAt    int             // the fix number from which uncertain starts counting
	arm            float64         // the camera hangs this far behind pos (the character)
	blindYaw       float64         // views turned more than this from yaw 0 do not localize (0: all do)
	noise          *rand.Rand      // pose noise as underwater: ±4° and ±0.3 units
	keys           map[string]bool // keys down besides forward (CTRL, F, R)
	minPitch       float64         // the lowest camera pitch seen
	route          []map3d.RoutePose
}

func (w *swimWorld) forward() [3]float64 {
	y, p := w.yaw*math.Pi/180, w.pitch*math.Pi/180
	return [3]float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
}

func (w *swimWorld) Locate(_ context.Context, img image.Image) (map3d.Fix, error) {
	w.fixes++
	if w.held { // 200 ms between frames with forward down
		w.move(200)
	}
	if w.keys["CTRL"] && w.keys["F"] {
		w.pos[1] -= w.speed * 200
	} else if w.keys["CTRL"] && w.keys["R"] {
		w.pos[1] += w.speed * 200
	}
	w.minPitch = math.Min(w.minPitch, w.pitch)
	f := w.forward()
	cam := w.pos
	for i := range cam {
		cam[i] -= w.arm * f[i]
	}
	if w.blindYaw > 0 && math.Abs(w.yaw) > w.blindYaw {
		return map3d.Fix{State: map3d.StateLost, Mode: "retrieve", Inliers: 12}, nil
	}
	if w.uncertain > 0 && w.fixes >= w.uncertainAt {
		w.uncertain--
		return map3d.Fix{State: map3d.StateUncertain, Mode: "track", Inliers: 60, Position: w.pos[:], Forward: f[:]}, nil
	}
	if w.noise != nil {
		y, p := (w.yaw+8*(w.noise.Float64()-.5))*math.Pi/180, (w.pitch+8*(w.noise.Float64()-.5))*math.Pi/180
		f = [3]float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
		for i := range cam {
			cam[i] += .6 * (w.noise.Float64() - .5)
		}
	}
	return map3d.Fix{State: map3d.StateLocated, Mode: "track", Inliers: 900, Position: append([]float64(nil), cam[:]...), Forward: f[:]}, nil
}

func (w *swimWorld) Map3D(context.Context, Map3DSpec) (Map3DLocator, error) { return w, nil }
func (w *swimWorld) MapRoute(string) ([]map3d.RoutePose, error)             { return w.route, nil }

func (w *swimWorld) Observe(context.Context, []Reading) (nav.Frame, time.Time, error) {
	return nav.Frame{Image: image.NewRGBA(image.Rect(0, 0, 4, 4))}, time.Now(), nil
}
func (w *swimWorld) Reflex(context.Context, nav.Frame, []string) (string, error) { return "", nil }
func (w *swimWorld) Arrive(context.Context, RouteWaypoint) error                 { return nil }

func (w *swimWorld) Execute(_ context.Context, c nav.Choice) error {
	w.inputs++
	for _, s := range c.Steps {
		switch s.Action {
		case "mouse_move_rel":
			w.yaw += float64(s.DX) / w.yawPx
			dy := float64(s.DY)
			if w.invert {
				dy = -dy
			}
			w.pitch = math.Max(-80, math.Min(80, w.pitch-dy/w.pitchPx))
		case "key_hold":
			if s.Key == "W" {
				w.move(float64(s.DurationMS))
			}
		case "key_down":
			w.held = w.held || s.Key == "W"
			if w.keys == nil {
				w.keys = map[string]bool{}
			}
			w.keys[s.Key] = true
		case "key_up":
			if s.Key == "W" && w.held {
				w.held = false
				w.releases++
			}
			delete(w.keys, s.Key)
		}
	}
	return nil
}

func (w *swimWorld) move(ms float64) {
	f := w.forward()
	if w.ground {
		y := w.yaw * math.Pi / 180
		f = [3]float64{math.Sin(y), 0, -math.Cos(y)}
	}
	for i := range w.pos {
		w.pos[i] += f[i] * w.speed * ms
	}
}

// spiral is a route that dives while it turns, as a passage underwater.
func spiral() []map3d.RoutePose {
	var out []map3d.RoutePose
	for i := 0; i <= 80; i++ {
		a := float64(i) / 80 * math.Pi
		out = append(out, map3d.RoutePose{T: 1926 + float64(i)*0.25, Position: [3]float64{12 * math.Sin(a), -0.15 * float64(i), -12*(1-math.Cos(a)) - 0.2*float64(i)}})
	}
	return out
}

func swimParams() NavigateParams {
	return NavigateParams{
		Localizer:     LocalizerSpec{Kind: LocalizerMap3D, Map3D: &Map3DSpec{Map: "clione-v2", HFOVDeg: 74.8}},
		Target:        TargetSpec{Kind: TargetMapRoute, From: 1926, Spacing: 4},
		Steering:      nav.SteeringCamera3D,
		Controls:      nav.Controls{TurnToleranceDeg: 12, WalkMS: 800, ProbeMS: 300},
		ArrivalRadius: 1.5, StuckThreshold: 0.05, StuckObservations: 4, MaxSteps: 400, TimeoutMS: 60000,
	}
}

func TestMap3DLegSwimsADivingRouteWithUncalibratedGains(t *testing.T) {
	for _, invert := range []bool{false, true} {
		w := &swimWorld{route: spiral(), yaw: 70, pitch: 10, yawPx: 7, pitchPx: 5, invert: invert, speed: 0.004}
		w.pos = w.route[0].Position
		p := swimParams()
		route, err := MapRoute("clione-v2", w.route, p.Target, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(route.Waypoints) < 5 || route.Waypoints[0].ID == route.Waypoints[1].ID {
			t.Fatalf("route %+v", route.Waypoints)
		}
		var steps []LegStep
		res, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) })
		if err != nil {
			t.Fatalf("invert=%v: %v after %d steps; at %v yaw %.0f pitch %.0f", invert, err, len(steps), w.pos, w.yaw, w.pitch)
		}
		if len(res.Reached) != len(route.Waypoints) {
			t.Fatalf("reached %d of %d", len(res.Reached), len(route.Waypoints))
		}
		end := w.route[len(w.route)-1].Position
		if d := nav.Distance(MapPoint(w.pos), MapPoint(end)); d > p.ArrivalRadius {
			t.Fatalf("ended %.2f from the route's end", d)
		}
		dived := false
		for _, s := range steps {
			dived = dived || s.Command == "swim_forward"
		}
		if !dived || len(steps) > 300 {
			t.Fatalf("invert=%v: %d steps, swam %v", invert, len(steps), dived)
		}
	}
}

func TestMap3DLegSendsNoInputOnAnUncertainFix(t *testing.T) {
	w := &swimWorld{route: spiral(), yawPx: 4, pitchPx: 4, speed: 0.004, uncertain: 3}
	w.pos = w.route[0].Position
	p := swimParams()
	p.MaxLost = 3
	route, err := MapRoute("clione-v2", w.route, p.Target, false)
	if err != nil {
		t.Fatal(err)
	}
	var steps []LegStep
	_, err = RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) })
	if !errors.Is(err, ErrLegLost) || w.inputs != 0 || len(steps) != 3 {
		t.Fatalf("err %v, %d inputs, %d steps", err, w.inputs, len(steps))
	}
	if !steps[0].Lost || !strings.Contains(steps[0].Miss, "uncertain") {
		t.Fatalf("step %+v", steps[0])
	}
}

func TestMap3DLegWalksTheGroundWithItsHeading(t *testing.T) {
	// On land the camera's heading comes with every fix; ground steering
	// needs no probe walk, and the map's pitch does not matter.
	var flat []map3d.RoutePose
	for i := 0; i <= 40; i++ {
		flat = append(flat, map3d.RoutePose{T: 1950 + float64(i)*0.5, Position: [3]float64{0.5 * float64(i), 1, -float64(i)}})
	}
	w := &swimWorld{route: flat, yaw: -40, pitch: -15, yawPx: 6, pitchPx: 4, speed: 0.005, ground: true}
	w.pos = flat[0].Position
	p := swimParams()
	p.Steering, p.Target.From = nav.SteeringGround, 1950
	route, err := MapRoute("clione-v2", flat, p.Target, false)
	if err != nil {
		t.Fatal(err)
	}
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps", err, len(steps))
	}
	if steps[0].Command == "move_forward_probe" && steps[0].Known && steps[0].Error > 20 {
		t.Fatalf("probed although the heading was known: %+v", steps[0])
	}
}

func TestMap3DParamsValidate(t *testing.T) {
	ok := swimParams()
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*NavigateParams){
		"no block":     func(p *NavigateParams) { p.Localizer.Map3D = nil },
		"bad map name": func(p *NavigateParams) { p.Localizer.Map3D = &Map3DSpec{Map: "../x"} },
		"hud off frame": func(p *NavigateParams) {
			p.Localizer.Map3D = &Map3DSpec{Map: "m", HUD: [][4]float64{{0.9, 0, 0.2, 0.1}}}
		},
		"fov":            func(p *NavigateParams) { p.Localizer.Map3D = &Map3DSpec{Map: "m", HFOVDeg: 200} },
		"map_build":      func(p *NavigateParams) { p.Localizer.Map3D = &Map3DSpec{Map: "m", MapBuild: "not hex"} },
		"route attached": func(p *NavigateParams) { p.Target.Route = "r" },
		"to before from": func(p *NavigateParams) { p.Target.To = 1900 },
		"camera3d on hud": func(p *NavigateParams) {
			p.Localizer = LocalizerSpec{Kind: LocalizerHUDCoords, Coords: &Reading{Name: "pos", Node: "N", Kind: KindText}}
		},
		"map_route on hud": func(p *NavigateParams) {
			p.Steering = ""
			p.Localizer = LocalizerSpec{Kind: LocalizerHUDCoords, Coords: &Reading{Name: "pos", Node: "N", Kind: KindText}}
		},
	}
	for name, mutate := range bad {
		p := swimParams()
		mutate(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestMapFrameConversions(t *testing.T) {
	// Facing along the route (-Z) is leg heading 90°; a right turn (+X)
	// lowers it to 0°, so map3d's chirality is -1.
	if h, p := MapHeading([]float64{0, 0, -1}); math.Abs(h-90) > 1e-9 || p != 0 {
		t.Fatalf("forward %v %v", h, p)
	}
	if h, _ := MapHeading([]float64{1, 0, 0}); math.Abs(h) > 1e-9 {
		t.Fatalf("right %v", h)
	}
	if _, p := MapHeading([]float64{0, 0.5, -math.Sqrt(0.75)}); math.Abs(p-30) > 1e-9 {
		t.Fatalf("pitch %v", p)
	}
	if pt := MapPoint([3]float64{1, 2, 3}); pt != (nav.Point{X: 1, Y: -3, Z: 2}) {
		t.Fatalf("point %+v", pt)
	}
	if _, err := MapRoute("m", spiral(), TargetSpec{From: 3000}, false); err == nil {
		t.Fatal("a window past the route was accepted")
	}
	r, err := MapRoute("m", spiral(), TargetSpec{From: 1930, To: 1940, Spacing: 50}, false)
	if err != nil || len(r.Waypoints) != 1 || r.Waypoints[0].ID != "t1940.0" {
		t.Fatalf("one long step %+v %v", r, err)
	}
}

func TestMap3DLegResumesFromWhereTheActorIs(t *testing.T) {
	w := &swimWorld{route: spiral(), yaw: 120, pitch: -20, yawPx: 5, pitchPx: 5, speed: 0.004}
	w.pos = w.route[45].Position // halfway down the passage
	p := swimParams()
	route, err := MapRoute("clione-v2", w.route, p.Target, false)
	if err != nil {
		t.Fatal(err)
	}
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps", err, len(steps))
	}
	ids := map[string]int{}
	for i, wp := range route.Waypoints {
		ids[wp.ID] = i
	}
	if steps[0].Skipped < 3 || ids[steps[0].Waypoint] < 3 {
		t.Fatalf("started at %s, skipped %d", steps[0].Waypoint, steps[0].Skipped)
	}
	for i := 1; i < len(steps); i++ {
		if ids[steps[i].Waypoint] < ids[steps[i-1].Waypoint] {
			t.Fatalf("went back from %s to %s", steps[i-1].Waypoint, steps[i].Waypoint)
		}
	}
}

func TestMap3DLegRefusesToStartOffTheRoute(t *testing.T) {
	w := &swimWorld{route: spiral(), yawPx: 4, pitchPx: 4, speed: 0.004}
	w.pos = w.route[20].Position
	w.pos[0] += 30 // across the lake from the passage
	p := swimParams()
	route, _ := MapRoute("clione-v2", w.route, p.Target, false)
	var steps []LegStep
	_, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) })
	if !errors.Is(err, ErrLegOffRoute) || w.inputs != 0 || len(steps) != 1 || steps[0].Offset < 25 {
		t.Fatalf("err %v, %d inputs, steps %+v", err, w.inputs, steps)
	}
	// A wider max_offset lets it come back to the route instead.
	p.Target.MaxOffset = 40
	w.pos = w.route[20].Position
	w.pos[0] += 12
	if _, err := RunLeg(context.Background(), p, route, w, nil); err != nil {
		t.Fatalf("within max_offset: %v", err)
	}
}

// pushedWorld is swept off the route after a few inputs, as by a current
// or a knock-back.
type pushedWorld struct {
	*swimWorld
	after int
}

func (w *pushedWorld) Execute(ctx context.Context, c nav.Choice) error {
	err := w.swimWorld.Execute(ctx, c)
	if w.inputs == w.after {
		w.pos[1] -= 25
	}
	return err
}

func (w *pushedWorld) Map3D(context.Context, Map3DSpec) (Map3DLocator, error) {
	return w.swimWorld, nil
}

func TestMap3DLegStopsWhenSweptOffTheRoute(t *testing.T) {
	w := &pushedWorld{swimWorld: &swimWorld{route: spiral(), yaw: 70, pitch: 10, yawPx: 7, pitchPx: 5, speed: 0.004}, after: 6}
	w.pos = w.route[0].Position
	p := swimParams()
	route, _ := MapRoute("clione-v2", w.route, p.Target, false)
	_, err := RunLeg(context.Background(), p, route, w, nil)
	if !errors.Is(err, ErrLegOffRoute) || w.inputs != w.after {
		t.Fatalf("err %v after %d inputs", err, w.inputs)
	}
}

func TestMap3DLegLevelsACameraTurnedToTheGround(t *testing.T) {
	var flat []map3d.RoutePose
	for i := 0; i <= 20; i++ {
		flat = append(flat, map3d.RoutePose{T: 1950 + float64(i)*0.5, Position: [3]float64{0, 1, -float64(i)}})
	}
	w := &swimWorld{route: flat, yaw: 0, pitch: -62, yawPx: 6, pitchPx: 7, speed: 0.005, ground: true}
	w.pos = flat[0].Position
	p := swimParams()
	p.Steering, p.Target.From = nav.SteeringGround, 1950
	route, _ := MapRoute("clione-v2", flat, p.Target, false)
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps", err, len(steps))
	}
	if steps[0].Command != "level_camera" || math.Abs(w.pitch-(-10)) > 20 {
		t.Fatalf("first %q, ended at pitch %.0f", steps[0].Command, w.pitch)
	}
}

func TestMap3DLegHoldsForwardAcrossObservations(t *testing.T) {
	for _, steering := range []string{nav.SteeringCamera3D, nav.SteeringGround} {
		w := &swimWorld{route: spiral(), yaw: 60, pitch: -10, yawPx: 6, pitchPx: 5, speed: 0.004, ground: steering == nav.SteeringGround}
		if w.ground { // a level path for walking
			for i := range w.route {
				w.route[i].Position[1] = 1
			}
		}
		w.pos = w.route[0].Position
		p := swimParams()
		p.Steering, p.Controls.ContinuousForward = steering, true
		route, _ := MapRoute("clione-v2", w.route, p.Target, false)
		var steps []LegStep
		if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
			t.Fatalf("%s: %v after %d steps", steering, err, len(steps))
		}
		moving := 0
		for _, s := range steps {
			if strings.HasSuffix(s.Command, "_forward_hold") {
				moving++
			}
		}
		// forward stays down across most observations; the leg's end lets go
		if w.held || moving < len(steps)/2 || w.releases > len(route.Waypoints)+2 {
			t.Fatalf("%s: held at the end %v, %d of %d steps moving, %d releases", steering, w.held, moving, len(steps), w.releases)
		}
	}
}

func TestMap3DLegReleasesForwardOnAnUncertainFix(t *testing.T) {
	w := &swimWorld{route: spiral(), yaw: 60, pitch: -10, yawPx: 6, pitchPx: 5, speed: 0.004, uncertain: 2, uncertainAt: 8}
	w.pos = w.route[0].Position
	p := swimParams()
	p.Controls.ContinuousForward = true
	route, _ := MapRoute("clione-v2", w.route, p.Target, false)
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatal(err)
	}
	for i, s := range steps {
		if s.Lost && i > 0 && steps[i-1].Command == "swim_forward_hold" && w.releases == 0 {
			t.Fatal("forward stayed down through a frame without a fix")
		}
	}
	if w.releases == 0 || w.held {
		t.Fatalf("%d releases, held %v", w.releases, w.held)
	}
}

// zigzag is a walk with sharp turns; its keyframes carry the video
// character's position, and the video camera hangs 3 units behind it.
func zigzag() []map3d.RoutePose {
	var out []map3d.RoutePose
	pts := [][2]float64{{0, 0}, {0, -6}, {5, -9}, {0, -13}, {-5, -16}, {0, -21}}
	t := 1950.0
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		dx, dz := b[0]-a[0], b[1]-a[1]
		l := math.Hypot(dx, dz)
		for k := 0; k < int(l*4); k++ {
			u := float64(k) / (l * 4)
			c := [3]float64{a[0] + u*dx, 1, a[1] + u*dz}
			out = append(out, map3d.RoutePose{T: t, Character: c, HasCharacter: true,
				Position: [3]float64{c[0] - 3*dx/l, 2, c[2] - 3*dz/l}})
			t += 0.1
		}
	}
	return out
}

func TestMap3DLegFollowsTheCharacterNotTheSwingingCamera(t *testing.T) {
	w := &swimWorld{route: zigzag(), yaw: 0, pitch: -10, yawPx: 5, pitchPx: 5, speed: 0.004, ground: true, arm: 4.5}
	w.pos = w.route[0].Character
	p := swimParams()
	p.Steering, p.Target.From, p.Target.Spacing = nav.SteeringGround, 1950, 3
	p.Localizer.Map3D.CameraArm = 4.5
	p.Controls.ContinuousForward = true
	route, err := MapRoute("clione-v2", w.route, p.Target, true)
	if err != nil {
		t.Fatal(err)
	}
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps", err, len(steps))
	}
	end := w.route[len(w.route)-1].Character
	if d := math.Hypot(w.pos[0]-end[0], w.pos[2]-end[2]); d > p.ArrivalRadius || len(steps) > 150 {
		t.Fatalf("ended %.1f from the end after %d steps", d, len(steps))
	}
	if _, err := MapRoute("clione-v2", spiral(), TargetSpec{From: 1926}, true); err == nil {
		t.Fatal("a map without characters gave a character route")
	}
}

func TestMap3DLegTurnsBackWhenATurnLosesTheView(t *testing.T) {
	// The waypoint lies 90° to the right, but views turned past 40° do not
	// localize: the turn loses the fix and the leg turns back to it.
	var east []map3d.RoutePose
	for i := 0; i <= 20; i++ {
		east = append(east, map3d.RoutePose{T: 1950 + float64(i)*0.5, Position: [3]float64{float64(i), 1, 0}})
	}
	w := &swimWorld{route: east, yaw: 0, pitch: -10, yawPx: 4, pitchPx: 4, speed: 0.004, ground: true, blindYaw: 40}
	w.pos = east[0].Position
	p := swimParams()
	p.Steering, p.Target.From, p.MaxLost, p.MaxSteps = nav.SteeringGround, 1950, 4, 30
	route, _ := MapRoute("clione-v2", east, p.Target, false)
	var steps []LegStep
	_, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) })
	undone := false
	for _, s := range steps {
		undone = undone || s.Command == "undo_turn"
	}
	if !undone || err == nil {
		t.Fatalf("undo %v, err %v, steps %d", undone, err, len(steps))
	}
	if math.Abs(w.yaw) > 40 {
		t.Fatalf("left at yaw %.0f, outside the view that localizes", w.yaw)
	}
}

// characterSpiral is spiral() as the video character's path, the video
// camera 7 units behind it along the route, as underwater.
func characterSpiral() []map3d.RoutePose {
	r := spiral()
	for i := range r {
		r[i].Character, r[i].HasCharacter = r[i].Position, true
		j := min(i+1, len(r)-1)
		if j == i {
			j = i - 1
		}
		var d [3]float64
		l := 0.0
		for k := range d {
			d[k] = r[j].Position[k] - r[i].Position[k]
			if j < i {
				d[k] = -d[k]
			}
			l += d[k] * d[k]
		}
		for k := range d {
			r[i].Position[k] -= 7 * d[k] / math.Sqrt(l)
		}
	}
	return r
}

func TestMap3DLegSwimsTheCharacterWithALongArm(t *testing.T) {
	w := &swimWorld{route: characterSpiral(), yaw: 50, pitch: 0, yawPx: 6, pitchPx: 5, speed: 0.004, arm: 7}
	w.pos = w.route[0].Character
	p := swimParams()
	p.Localizer.Map3D.CameraArm = 7
	p.Controls.ContinuousForward, p.Controls.LookaheadUnits = true, 8
	p.Target.Spacing = 3
	route, err := MapRoute("clione-v2", w.route, p.Target, true)
	if err != nil {
		t.Fatal(err)
	}
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps at %v", err, len(steps), w.pos)
	}
	if len(steps) > 250 {
		t.Fatalf("%d steps", len(steps))
	}
}

func TestMap3DLegCoastsThroughABriefLoss(t *testing.T) {
	w := &swimWorld{route: spiral(), yaw: 60, pitch: -10, yawPx: 6, pitchPx: 5, speed: 0.004, uncertain: 3, uncertainAt: 10}
	w.pos = w.route[0].Position
	p := swimParams()
	p.Controls.ContinuousForward, p.CoastMS = true, 2000
	route, _ := MapRoute("clione-v2", w.route, p.Target, false)
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatal(err)
	}
	coasted := 0
	for _, s := range steps {
		if s.Lost && s.Command == "coast" {
			coasted++
		}
	}
	if coasted != 3 {
		t.Fatalf("coasted through %d of the 3 lost frames", coasted)
	}
}

func TestMap3DLegSwimsThroughANoisyPose(t *testing.T) {
	for seed := int64(1); seed <= 5; seed++ {
		w := &swimWorld{route: spiral(), yaw: 50, pitch: -10, yawPx: 6, pitchPx: 5, speed: 0.004, noise: rand.New(rand.NewSource(seed))}
		w.pos = w.route[0].Position
		p := swimParams()
		p.Controls.ContinuousForward, p.Controls.LookaheadUnits = true, 8
		route, _ := MapRoute("clione-v2", w.route, p.Target, false)
		var steps []LegStep
		if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
			t.Fatalf("seed %d: %v after %d steps at pitch %.0f", seed, err, len(steps), w.pitch)
		}
		if w.pitch > 30 || w.pitch < -70 {
			t.Fatalf("seed %d: the camera ended at pitch %.0f", seed, w.pitch)
		}
	}
}

func TestMap3DLegDivesWithKeysKeepingTheCameraLevel(t *testing.T) {
	w := &swimWorld{route: spiral(), yaw: 50, pitch: -5, yawPx: 6, pitchPx: 5, speed: 0.004}
	w.pos = w.route[0].Position
	p := swimParams()
	p.Controls.ContinuousForward, p.Controls.LookaheadUnits = true, 8
	p.Controls.Descend, p.Controls.Ascend = []string{"CTRL", "F"}, []string{"CTRL", "R"}
	route, _ := MapRoute("clione-v2", w.route, p.Target, false)
	var steps []LegStep
	if _, err := RunLeg(context.Background(), p, route, w, func(s LegStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("%v after %d steps at %v pitch %.0f", err, len(steps), w.pos, w.pitch)
	}
	if w.minPitch < -30 || len(w.keys) != 0 || w.held {
		t.Fatalf("lowest pitch %.0f, keys left down %v %v", w.minPitch, w.keys, w.held)
	}
}
