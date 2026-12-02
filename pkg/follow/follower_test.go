package follow

import (
	"errors"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// path is the route's character path at u in [0, 1]: a bend, and with dive
// a descent, over 30 seconds of video.
func path(u float64, dive bool) [3]float64 {
	y := 0.0
	if dive {
		y = -8 * u
	}
	return [3]float64{15 * math.Sin(math.Pi*u), y, -40 * u}
}

// teach is the video: the author's camera 3 units behind the character,
// looking where the character goes (15° down on land, where pitch does not
// steer).
func teach(dive bool) []map3d.RoutePose { return teachArm(dive, 3) }

// teachArm is the video with the author's camera arm units behind.
func teachArm(dive bool, arm float64) []map3d.RoutePose {
	var out []map3d.RoutePose
	const n = 300
	for i := 0; i <= n; i++ {
		u := float64(i) / n
		a, b := path(math.Max(0, u-0.005), dive), path(math.Min(1, u+0.005), dive)
		var f [3]float64
		l := 0.0
		for k := range f {
			f[k] = b[k] - a[k]
			l += f[k] * f[k]
		}
		for k := range f {
			f[k] /= math.Sqrt(l)
		}
		if !dive {
			y := math.Atan2(f[0], -f[2])
			p := -15 * math.Pi / 180
			f = [3]float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
		}
		c := path(u, dive)
		for k := range c {
			c[k] -= arm * f[k]
		}
		out = append(out, map3d.RoutePose{T: 1900 + 30*u, Position: c, Forward: f})
	}
	return out
}

// game is a third-person game where the actor moves where the camera looks:
// the mouse turns the view at gains the follower knows only roughly, after
// a delay; forward moves the character, horizontally on land; the camera
// hangs arm units behind it; the map localizes a frame with noise, late.
type game struct {
	pos            [3]float64
	yaw, pitch     float64
	yawPx, pitchPx float64
	swim           bool
	arm, speed     float64
	forward        bool
	sprint         bool // half again as fast
	pending        []pendingMove
	rng            *rand.Rand
	blind          [2]float64 // seconds of the run when nothing localizes
	// period is the time between captures (0: 150 ms). wrong, when set,
	// may replace a fix by a wrong one. boost multiplies the speed during
	// its seconds of the run. signal, when set, is asked at every capture
	// whether a signal shows, and names it.
	period float64
	wrong  func(elapsed float64, fix map3d.Fix) map3d.Fix
	boost  [3]float64 // from, to, factor
	signal func(g *game) string
	now    float64
	// takeOffs counts the take-off taps; sprintFlying says the run
	// sprinted on a flown stretch.
	takeOffs     int
	sprintFlying bool
	// tick, when set, is called after every step of the game.
	tick func(g *game)
}

type pendingMove struct {
	at     time.Time
	dx, dy int
}

func (g *game) view() [3]float64 {
	y, p := g.yaw*math.Pi/180, g.pitch*math.Pi/180
	return [3]float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
}

func (g *game) step(now time.Time, dt float64) {
	kept := g.pending[:0]
	for _, m := range g.pending {
		if now.Before(m.at) {
			kept = append(kept, m)
			continue
		}
		g.yaw += float64(m.dx) / g.yawPx
		g.pitch = math.Max(-80, math.Min(80, g.pitch-float64(m.dy)/g.pitchPx))
	}
	g.pending = kept
	if !g.forward {
		return
	}
	f := g.view()
	if !g.swim {
		y := g.yaw * math.Pi / 180
		f = [3]float64{math.Sin(y), 0, -math.Cos(y)}
	}
	speed := g.speed * map[bool]float64{false: 1, true: 1.5}[g.sprint]
	if g.now >= g.boost[0] && g.now < g.boost[1] {
		speed *= g.boost[2]
	}
	for k := range g.pos {
		g.pos[k] += f[k] * speed * dt
	}
}

func (g *game) fix(elapsed float64) map3d.Fix {
	if elapsed >= g.blind[0] && elapsed < g.blind[1] {
		return map3d.Fix{State: map3d.StateLost}
	}
	f := g.view()
	n := func(a float64) float64 { return a * (g.rng.Float64() - 0.5) }
	y, p := (g.yaw+n(4))*math.Pi/180, (g.pitch+n(4))*math.Pi/180
	fn := []float64{math.Sin(y) * math.Cos(p), math.Sin(p), -math.Cos(y) * math.Cos(p)}
	pos := make([]float64, 3)
	for k := range pos {
		pos[k] = g.pos[k] - g.arm*f[k] + n(0.6)
	}
	out := map3d.Fix{State: map3d.StateLocated, Position: pos, Forward: fn, Inliers: 800}
	if g.wrong != nil {
		out = g.wrong(elapsed, out)
	}
	return out
}

// run plays the game against the follower for up to limit seconds; it
// returns the last decision and how far the actor got from the route.
func run(t *testing.T, f *Follower, g *game, limit float64) (Decision, float64) {
	t.Helper()
	start := time.Unix(1000, 0)
	type delivery struct {
		at, captured time.Time
		fix          map3d.Fix
	}
	var inbox []delivery
	var last Decision
	maxOff := 0.0
	nextCapture, nextTick := start, start
	period := 150 * time.Millisecond
	if g.period > 0 {
		period = time.Duration(g.period * float64(time.Second))
	}
	for now := start; now.Sub(start).Seconds() < limit; now = now.Add(10 * time.Millisecond) {
		g.now = now.Sub(start).Seconds()
		g.step(now, 0.01)
		if g.tick != nil {
			g.tick(g)
		}
		if !now.Before(nextCapture) {
			inbox = append(inbox, delivery{at: now.Add(150 * time.Millisecond), captured: now, fix: g.fix(now.Sub(start).Seconds())})
			nextCapture = now.Add(period)
			if g.signal != nil {
				if name := g.signal(g); name != "" {
					f.OnSignal(name, now)
				}
			}
		}
		for len(inbox) > 0 && !now.Before(inbox[0].at) {
			if err := f.OnFix(inbox[0].fix, inbox[0].captured); err != nil {
				return Decision{Done: true, Err: err}, maxOff
			}
			inbox = inbox[1:]
		}
		if !now.Before(nextTick) {
			last = f.Tick(now)
			if last.DX != 0 || last.DY != 0 {
				g.pending = append(g.pending, pendingMove{at: now.Add(40 * time.Millisecond), dx: last.DX, dy: last.DY})
			}
			g.forward, g.sprint = last.Forward, last.Sprint
			if last.TakeOff {
				g.takeOffs++
			}
			if last.Sprint && last.Status.Mode == Fly {
				g.sprintFlying = true
			}
			nextTick = now.Add(10 * time.Millisecond)
			if last.Done {
				return last, maxOff
			}
			if pr, ok := f.track.Project(g.pos, 0, 1e9); ok {
				maxOff = math.Max(maxOff, pr.Offset)
			}
		}
	}
	return last, maxOff
}

func newGame(swim bool, seed int64) *game {
	g := &game{yawPx: 5, pitchPx: 6, swim: swim, arm: 4, speed: 3, rng: rand.New(rand.NewSource(seed)), blind: [2]float64{10, 12}}
	g.pos = path(0, swim)
	g.yaw, g.pitch = 25, -5 // not where the author looked
	return g
}

func TestFollowerRepeatsATurningDivingRoute(t *testing.T) {
	for _, swim := range []bool{true, false} {
		for seed := int64(1); seed <= 4; seed++ {
			tr, err := NewTrack(teach(swim), map[bool][]Span{true: {{From: 1900, To: 1931, Mode: Swim}}}[swim], 0.25)
			if err != nil {
				t.Fatal(err)
			}
			g := newGame(swim, seed)
			// calibrated gains 25% off the game's, and learned on the way
			// even seeds sprint, on a stamina of 3 s
			sprintS := 0.0
			if seed%2 == 0 {
				sprintS = 3
			}
			f, err := New(tr, Gains{YawPxPerDeg: 4, PitchPxPerDeg: 7.5}, Params{AdaptGains: true, SprintS: sprintS, SprintRestS: 3})
			if err != nil {
				t.Fatal(err)
			}
			d, maxOff := run(t, f, g, 90)
			t.Logf("swim=%v seed %d: done at s %.1f, %.1f off the route at most, gains learned yaw x%.2f pitch x%.2f",
				swim, seed, d.Status.S, maxOff, f.yawScale, f.pScale)
			end := path(1, swim)
			gap := math.Sqrt(sq(g.pos[0]-end[0]) + sq(g.pos[1]-end[1]) + sq(g.pos[2]-end[2]))
			if !d.Done || d.Err != nil || gap > 4 || maxOff > 4 {
				t.Fatalf("swim=%v seed %d: done %v err %v, ended %.1f from the end, %.1f off the route at most, s %.1f",
					swim, seed, d.Done, d.Err, gap, maxOff, d.Status.S)
			}
		}
	}
}

// Off the ground into a flight: the take-off key is tapped once, where the
// route leaves the ground, and never sprinted in the air (Quick Fly).
func TestFollowerTakesOffOnceWhereTheRouteFlies(t *testing.T) {
	for _, c := range []struct {
		spans []Span
		want  int
	}{
		{[]Span{{From: 1912, To: 1931, Mode: Fly}}, 1},
		{[]Span{{From: 1900, To: 1931, Mode: Fly}}, 0}, // already flying: the recipe took off
	} {
		tr, err := NewTrack(teach(true), c.spans, 0.25)
		if err != nil {
			t.Fatal(err)
		}
		g := newGame(true, 3)
		f, err := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{SprintS: 3, SprintRestS: 3})
		if err != nil {
			t.Fatal(err)
		}
		d, _ := run(t, f, g, 90)
		if !d.Done || d.Err != nil || g.takeOffs != c.want || g.sprintFlying {
			t.Fatalf("spans %v: done %v err %v, take-offs %d (want %d), sprinted flying %v", c.spans, d.Done, d.Err, g.takeOffs, c.want, g.sprintFlying)
		}
	}
}

func TestFollowerAlignsTheViewInPlace(t *testing.T) {
	tr, _ := NewTrack(teach(false), nil, 0.25)
	g := newGame(false, 1)
	g.yaw, g.pitch = 80, 20
	f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{Hold: true})
	d, _ := run(t, f, g, 2)
	ref := tr.At(d.Status.L)
	if d.Done || g.forward || math.Abs(Wrap(g.yaw-ref.Yaw)) > 3 || math.Abs(g.pitch-ref.Pitch) > 3 {
		t.Fatalf("after 2 s: yaw %.1f pitch %.1f, the author's %.1f %.1f, forward %v", g.yaw, g.pitch, ref.Yaw, ref.Pitch, g.forward)
	}
	if moved := math.Hypot(g.pos[0]-path(0, false)[0], g.pos[2]-path(0, false)[2]); moved > 0.01 {
		t.Fatalf("moved %.2f while holding", moved)
	}
}

func TestFollowerRefusesToStartFarOffTheRouteAndStopsWhenBlind(t *testing.T) {
	tr, _ := NewTrack(teach(false), nil, 0.25)
	f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{})
	far := map3d.Fix{State: map3d.StateLocated, Position: []float64{-100, 0, 0}, Forward: []float64{0, 0, -1}}
	if err := f.OnFix(far, time.Unix(0, 0)); !errors.Is(err, ErrOffRoute) {
		t.Fatalf("off the route: %v", err)
	}
	if d := f.Tick(time.Unix(0, 0)); d.Forward || d.DX != 0 {
		t.Fatalf("moved before a fix: %+v", d)
	}
	g := newGame(false, 2)
	g.blind = [2]float64{3, 100}
	f, _ = New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{})
	d, _ := run(t, f, g, 30)
	if !errors.Is(d.Err, ErrLost) {
		t.Fatalf("blind: %+v", d)
	}
	if g.forward {
		t.Fatal("still moving forward when the run gave up")
	}
}

func TestTrackProjectsAcrossItsDirection(t *testing.T) {
	tr, _ := NewTrack([]map3d.RoutePose{
		{T: 0, Position: [3]float64{0, 0, 0}, Forward: [3]float64{0, 0, -1}},
		{T: 1, Position: [3]float64{0, 0, -10}, Forward: [3]float64{0, 0, -1}},
	}, []Span{{From: 0, To: 2, Mode: Swim}}, 0.01)
	pr, ok := tr.Project([3]float64{2, 1, -5}, 0, 100)
	if !ok || math.Abs(pr.L-5) > 1e-9 || math.Abs(pr.T-0.5) > 1e-9 || math.Abs(pr.Lateral-2) > 1e-9 || math.Abs(pr.Vertical-1) > 1e-9 {
		t.Fatalf("%+v", pr)
	}
	if p := tr.At(5); p.Mode != Swim || math.Abs(p.Pos[2]+5) > 1e-9 || math.Abs(p.Yaw) > 1e-9 || tr.Length() != 10 || tr.LAt(1) != 10 {
		t.Fatalf("%+v", p)
	}
	if Wrap(190) != -170 || Wrap(-190) != 170 {
		t.Fatal("wrap")
	}
}

func sq(v float64) float64 { return v * v }

// An author who stands at the start looking around for ten seconds adds no
// path: the follower neither waits there nor copies the looking around.
func TestFollowerSkipsAnAuthorStandingStill(t *testing.T) {
	route := teach(false)
	first := route[0]
	var idle []map3d.RoutePose
	// the camera swings about the character, 3 units behind it, a full
	// turn: 19 units of camera path, none of the actor's
	actor := path(0, false)
	for i := 0; i < 100; i++ {
		y := float64(i) * 3.6 * math.Pi / 180
		f := [3]float64{math.Sin(y) * math.Cos(-0.2), math.Sin(-0.2), -math.Cos(y) * math.Cos(-0.2)}
		idle = append(idle, map3d.RoutePose{T: 1890 + float64(i)*0.1,
			Position: [3]float64{actor[0] - 3*f[0], actor[1] - 3*f[1], actor[2] - 3*f[2]}, Forward: f})
	}
	_ = first
	tr, err := NewTrack(append(idle, route...), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if tr.LAt(1899.9) > 1 {
		t.Fatalf("ten seconds of standing still took %.2f units of path", tr.LAt(1899.9))
	}
	g := newGame(false, 3)
	f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{From: 1890})
	d, maxOff := run(t, f, g, 90)
	if !d.Done || d.Err != nil || maxOff > 4 {
		t.Fatalf("done %v err %v off %.1f at %.1f", d.Done, d.Err, maxOff, d.Status.S)
	}
}

// A leg that starts where a fight left the actor, 18 units beside the route
// and facing away, walks back to it first and then follows it to the end.
func TestFollowerWalksBackToTheRouteFirst(t *testing.T) {
	for _, swim := range []bool{false, true} {
		tr, _ := NewTrack(teach(swim), map[bool][]Span{true: {{From: 1900, To: 1931, Mode: Swim}}}[swim], 0.25)
		g := newGame(swim, 3)
		g.pos[0] -= 18
		g.yaw = 160
		f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{})
		probe, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{})
		if err := probe.OnFix(g.fix(0), time.Unix(1000, 0)); err != nil || !probe.Tick(time.Unix(1000, 0)).Status.Approach {
			t.Fatalf("swim=%v: 18 units off at the start does not walk back: %v", swim, err)
		}
		d, _ := run(t, f, g, 120)
		end := path(1, swim)
		gap := math.Sqrt(sq(g.pos[0]-end[0]) + sq(g.pos[1]-end[1]) + sq(g.pos[2]-end[2]))
		if !d.Done || d.Err != nil || gap > 4 {
			t.Fatalf("swim=%v: done %v err %v, ended %.1f from the end", swim, d.Done, d.Err, gap)
		}
	}
}

// An interruption freezes the progress: after it the follower waits for a
// fix, finds the actor near where it stopped and goes on.
func TestFollowerPicksUpAfterAnInterruption(t *testing.T) {
	tr, _ := NewTrack(teach(false), nil, 0.25)
	f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{})
	at := time.Unix(0, 0)
	on := func(pos [3]float64, s float64) error {
		return f.OnFix(map3d.Fix{State: map3d.StateLocated, Position: pos[:], Forward: []float64{0, 0, -1}}, at.Add(time.Duration(s*float64(time.Second))))
	}
	cam := func(u float64) [3]float64 { p := path(u, false); return [3]float64{p[0], p[1], p[2] + 3} }
	for i := 0; i <= 10; i++ { // walking: 0.1 of the route over 5 s
		if err := on(cam(0.01*float64(i)), 0.5*float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	f.Interrupted(at.Add(5 * time.Second))
	f.Resumed(at.Add(65 * time.Second)) // a minute's fight
	if d := f.Tick(at.Add(65100 * time.Millisecond)); d.Forward || d.DX != 0 || !d.Status.Reacquire {
		t.Fatalf("moved before a fix after the fight: %+v", d.Status)
	}
	if d := f.Tick(at.Add(70 * time.Second)); d.Done {
		t.Fatalf("gave up 5 s after the fight: %v", d.Err)
	}
	if err := on(cam(0.12), 70.2); err != nil {
		t.Fatalf("the actor where it fought: %v", err)
	}
	d := f.Tick(at.Add(70300 * time.Millisecond))
	if d.Status.Reacquire || d.Status.Approach || math.Abs(d.Status.L-tr.LAt(1900+30*0.12)) > 2 {
		t.Fatalf("after the first fix: %+v", d.Status)
	}
}
