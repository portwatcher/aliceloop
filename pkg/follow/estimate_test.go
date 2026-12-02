package follow

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

func TestBeliefMovesSpreadsAndIsNotMovedByOneObservation(t *testing.T) {
	b := newBelief(0, 100)
	b.around(20, 0.5)
	b.advance(3.1)
	if m := b.peak(); math.Abs(m-23.1) > 0.05 {
		t.Fatalf("advanced to %.2f, want 23.1", m)
	}
	before := b.sigma()
	b.spread(1.5)
	if s := b.sigma(); s < before+0.8 || math.Abs(b.peak()-23.1) > 0.1 {
		t.Fatalf("spread from %.2f to %.2f around %.2f", before, s, b.peak())
	}
	b.advance(200) // past the end: it stays there
	if m := b.peak(); math.Abs(m-100) > 0.3 {
		t.Fatalf("past the end: %.2f", m)
	}
	// an observation elsewhere: one does not move the belief, three do
	b.around(20, 0.5)
	far := func(i int) float64 { d := (b.at(i) - 40) / 0.75; return math.Exp(-d * d / 2) }
	b.observe(far, fixFloor, openShare, 10, 50)
	if m := b.peak(); math.Abs(m-20) > 0.5 {
		t.Fatalf("one observation 20 units away moved the belief to %.1f", m)
	}
	b.observe(far, fixFloor, openShare, 10, 50)
	b.observe(far, fixFloor, openShare, 10, 50)
	if m := b.peak(); math.Abs(m-40) > 0.5 {
		t.Fatalf("three observations at 40 left the belief at %.1f", m)
	}
	// one outside the stretch it is opened to never does
	b.around(20, 0.5)
	for i := 0; i < 6; i++ {
		b.observe(func(i int) float64 { d := (b.at(i) - 90) / 0.75; return math.Exp(-d * d / 2) }, fixFloor, openShare, 10, 50)
	}
	if m := b.peak(); math.Abs(m-20) > 0.5 {
		t.Fatalf("observations outside the open stretch moved the belief to %.1f", m)
	}
}

func TestTrackKnowsTheAuthorsPaceWhileMoving(t *testing.T) {
	// 10 s walking at 2 units a second, 20 s in a menu, 10 s swimming at 1
	var route []map3d.RoutePose
	z := 0.0
	for i := 0; i <= 400; i++ {
		s := float64(i) / 10
		switch {
		case s <= 10:
			z = 2 * s
		case s > 30:
			z = 20 + (s - 30)
		}
		route = append(route, map3d.RoutePose{T: s, Position: [3]float64{0, 0, -z}, Forward: [3]float64{0, 0, -1}})
	}
	tr, err := NewTrack(route, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := tr.At(8).Pace, tr.At(26).Pace; math.Abs(a-2) > 0.1 || math.Abs(b-1) > 0.1 {
		t.Fatalf("pace walking %.2f (want 2), swimming %.2f (want 1)", a, b)
	}
	if p := tr.At(20).Pace; p < 0.9 || p > 2.1 {
		t.Fatalf("pace where the author stood in a menu: %.2f", p)
	}
}

// follow runs a game on the bending route and reports how it ended.
func follow(t *testing.T, g *game, p Params, limit float64) (Decision, float64, *Follower) {
	t.Helper()
	tr, err := NewTrack(teach(false), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	f, err := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, p)
	if err != nil {
		t.Fatal(err)
	}
	d, maxOff := run(t, f, g, limit)
	return d, maxOff, f
}

func arrived(t *testing.T, what string, g *game, d Decision, maxOff, limit float64) {
	t.Helper()
	end := path(1, false)
	gap := math.Sqrt(sq(g.pos[0]-end[0]) + sq(g.pos[1]-end[1]) + sq(g.pos[2]-end[2]))
	if !d.Done || d.Err != nil || gap > 4 || maxOff > limit {
		t.Fatalf("%s: done %v err %v, ended %.1f from the end, %.1f off the route at most, s %.1f", what, d.Done, d.Err, gap, maxOff, d.Status.S)
	}
}

// A fix now and then comes from a frame that shows something else (an
// effect over the screen, a look-alike place): its view is turned by tens
// of degrees and its position is somewhere else on the route. None of them
// turns the camera or moves the progress.
func TestFollowerSetsAsideFixesWhoseViewDoesNotFit(t *testing.T) {
	for seed := int64(1); seed <= 3; seed++ {
		g := newGame(false, seed)
		g.blind = [2]float64{0, 0}
		n := 0
		g.wrong = func(elapsed float64, fix map3d.Fix) map3d.Fix {
			if n++; elapsed < 2 || n%7 != 0 {
				return fix
			}
			a := (60 + 90*g.rng.Float64()) * math.Pi / 180 // the view turned 60 to 150 degrees
			f := fix.Forward
			fix.Forward = []float64{f[0]*math.Cos(a) - f[2]*math.Sin(a), f[1], f[0]*math.Sin(a) + f[2]*math.Cos(a)}
			wrong := path(g.rng.Float64(), false)
			fix.Position = wrong[:]
			return fix
		}
		d, maxOff, f := follow(t, g, Params{}, 90)
		arrived(t, "one fix in seven wrong", g, d, maxOff, 4)
		if d.Status.Gated < 5 {
			t.Fatalf("seed %d: only %d fixes set aside", seed, d.Status.Gated)
		}
		t.Logf("seed %d: %d fixes set aside, %.1f off the route at most, pace x%.2f", seed, d.Status.Gated, maxOff, f.pace.walk)
	}
}

// A second fix that continues a fix set aside is believed: the camera was
// turned by something else (a cutscene), and the prediction was wrong.
func TestFollowerBelievesATurnTwoFixesAgreeOn(t *testing.T) {
	tr, _ := NewTrack(teach(false), nil, 0.25)
	f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{Hold: true})
	at := time.Unix(0, 0)
	p0 := tr.At(tr.LAt(1905))
	fix := func(yaw float64, ms int) error {
		y := yaw * math.Pi / 180
		return f.OnFix(map3d.Fix{State: map3d.StateLocated, Position: camAt(p0, math.Sin(y), 0, -math.Cos(y)), Forward: []float64{math.Sin(y), 0, -math.Cos(y)}},
			at.Add(time.Duration(ms)*time.Millisecond))
	}
	for i := 0; i < 3; i++ {
		if err := fix(p0.Yaw, 200*i); err != nil {
			t.Fatal(err)
		}
	}
	if err := fix(p0.Yaw+70, 600); err != nil || f.gated != 1 || math.Abs(Wrap(f.yaw-p0.Yaw)) > 1 {
		t.Fatalf("a fix 70 degrees off: err %v, gated %d, yaw %.1f (was %.1f)", err, f.gated, f.yaw, p0.Yaw)
	}
	if err := fix(p0.Yaw+71, 800); err != nil || math.Abs(Wrap(f.yaw-p0.Yaw-71)) > 1 {
		t.Fatalf("the second fix there: err %v, yaw %.1f, want %.1f", err, f.yaw, p0.Yaw+71)
	}
}

// onStretch reports whether the game's actor is between two video times of
// the route.
func onStretch(tr *Track, g *game, from, to float64) bool {
	pr, _ := tr.Project(g.pos, 0, 1e9)
	return pr.L >= tr.LAt(from) && pr.L < tr.LAt(to)
}

// Nothing localizes along a third of the route. Left to itself the follower
// coasts, stops, waits and gives up; with the stretch declared blind it
// keeps going on the author's views and pace and arrives.
func TestFollowerCrossesAStretchDeclaredBlind(t *testing.T) {
	tr, _ := NewTrack(teach(false), nil, 0.25)
	lost := func(g *game) func(float64, map3d.Fix) map3d.Fix {
		return func(_ float64, fix map3d.Fix) map3d.Fix {
			if onStretch(tr, g, 1910, 1920) {
				return map3d.Fix{State: map3d.StateLost}
			}
			return fix
		}
	}
	g := newGame(false, 2)
	g.blind = [2]float64{0, 0}
	g.wrong = lost(g)
	d, _, _ := follow(t, g, Params{StopS: 4}, 90)
	if !errors.Is(d.Err, ErrLost) {
		t.Fatalf("a third of the route blind, not declared: %+v", d)
	}
	g = newGame(false, 2)
	g.blind = [2]float64{0, 0}
	g.wrong = lost(g)
	d, maxOff, _ := follow(t, g, Params{StopS: 4, Blind: [][2]float64{{1909, 1921}}}, 90)
	arrived(t, "a third of the route blind, declared", g, d, maxOff, 5)
	t.Logf("declared blind: %.1f off the route at most", maxOff)
}

// A fix on a stretch declared blind is not believed, even a located one.
func TestFollowerIgnoresFixesOnABlindStretch(t *testing.T) {
	g := newGame(false, 1)
	g.blind = [2]float64{0, 0}
	wrongs := 0
	tr, _ := NewTrack(teach(false), nil, 0.25)
	g.wrong = func(_ float64, fix map3d.Fix) map3d.Fix {
		if !onStretch(tr, g, 1911, 1917) { // on the blind stretch every fix is a wrong place, with the right view
			return fix
		}
		wrongs++
		p := path(0.9, false)
		fix.Position = p[:]
		return fix
	}
	d, maxOff, _ := follow(t, g, Params{Blind: [][2]float64{{1910, 1918}}}, 90)
	arrived(t, "wrong fixes on a blind stretch", g, d, maxOff, 4)
	if wrongs < 10 {
		t.Fatalf("only %d wrong fixes were given", wrongs)
	}
}

// The actor is carried at three times its speed for a while with nothing to
// localize by (a ring's boost and its glow): the pace prediction falls
// behind, and the signal that shows at a known point of the route puts the
// progress right.
func TestASignalPutsTheProgressRight(t *testing.T) {
	// a straight route: 60 s of video at 1.5 map units a second, the camera 4 behind and level
	var route []map3d.RoutePose
	for i := 0; i <= 600; i++ {
		route = append(route, map3d.RoutePose{T: 1900 + float64(i)/10, Position: [3]float64{0, 0, 4 - 0.15*float64(i)}, Forward: [3]float64{0, 0, -1}})
	}
	tr, _ := NewTrack(route, nil, 0.25)
	const ring = 1930.0 // the signal's point: 45 units along
	run1 := func(withSignal bool) (atRing, after float64) {
		g := newGame(false, 1)
		g.pos, g.yaw, g.pitch = [3]float64{}, 0, 0
		g.blind = [2]float64{5, 100}
		g.boost = [3]float64{6, 8, 3} // 18 units in 2 s where the pace predicts 6
		f, _ := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6},
			Params{Blind: [][2]float64{{1905, 1960}}, Signals: []Signal{{Name: "ring", At: []float64{ring}}}})
		start := time.Unix(1000, 0)
		fired := false
		for now := start; now.Sub(start).Seconds() < 14; now = now.Add(10 * time.Millisecond) {
			el := now.Sub(start).Seconds()
			g.now = el
			g.step(now, 0.01)
			// a straight route says nothing of the arm: its track is the camera's path
			v := g.view()
			truth, _ := tr.Project([3]float64{g.pos[0] - g.arm*v[0], g.pos[1] - g.arm*v[1], g.pos[2] - g.arm*v[2]}, 0, 1e9)
			if int(math.Round(el*100))%15 == 0 {
				if err := f.OnFix(g.fix(el), now); err != nil {
					t.Fatal(err)
				}
			}
			d := f.Tick(now)
			g.yaw += float64(d.DX) / g.yawPx
			g.pitch -= float64(d.DY) / g.pitchPx
			g.forward = d.Forward
			if !fired && truth.L >= tr.LAt(ring) {
				fired = true
				atRing = truth.L - d.Status.L
				if withSignal {
					f.OnSignal("ring", now)
				}
			}
			if fired {
				after = truth.L - f.Tick(now).Status.L
			}
		}
		if !fired {
			t.Fatal("the actor never reached the ring")
		}
		return atRing, after
	}
	behind, left := run1(false)
	_, with := run1(true)
	t.Logf("at the ring the progress is %.1f map units behind; at the end %.1f without the signal, %.1f with it", behind, left, with)
	if behind < 6 || math.Abs(left) < 6 || math.Abs(with) > 2 {
		t.Fatalf("progress behind by %.1f at the ring, %.1f at the end without the signal, %.1f with it", behind, left, with)
	}
}

// A fix every 0.6 s instead of every 0.15 s: the author's pace carries the
// progress between them.
func TestFollowerNeedsOnlyAFixNowAndThen(t *testing.T) {
	for _, period := range []float64{0.6, 1.0} {
		g := newGame(false, 4)
		g.blind = [2]float64{0, 0}
		g.period = period
		d, maxOff, f := follow(t, g, Params{SprintS: 3, SprintRestS: 3}, 90)
		arrived(t, "sparse fixes", g, d, maxOff, 5)
		t.Logf("a fix every %.1f s: %.1f off the route at most, pace x%.2f, sprint x%.2f", period, maxOff, f.pace.walk, f.pace.rate(true))
	}
}

// One fix in five places the actor 12 units further along the route, with
// the right view (a look-alike stretch). The progress does not jump there.
func TestFollowerDoesNotJumpToASingleFixElsewhere(t *testing.T) {
	g := newGame(false, 3)
	g.blind = [2]float64{0, 0}
	tr, _ := NewTrack(teach(false), nil, 0.25)
	n := 0
	g.wrong = func(elapsed float64, fix map3d.Fix) map3d.Fix {
		if n++; elapsed < 2 || n%5 != 0 {
			return fix
		}
		pr, _ := tr.Project([3]float64{fix.Position[0], fix.Position[1], fix.Position[2]}, 0, 1e9)
		p := tr.At(pr.L + 12).Camera()
		fix.Position = p[:]
		return fix
	}
	d, maxOff, _ := follow(t, g, Params{}, 90)
	arrived(t, "one fix in five 12 units ahead", g, d, maxOff, 4.5)
}
