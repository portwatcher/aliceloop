package follow

import (
	"math"
	"sort"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// The route is filmed from behind the character; the track is the
// character's path, and the arm is measured from the route itself.
func TestTrackMeasuresTheArmAndFollowsTheActor(t *testing.T) {
	for _, arm := range []float64{3, 7, 14} {
		tr, err := NewTrack(teachArm(false, arm), nil, 0.25)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range []float64{0.1, 0.5, 0.9} {
			want := path(u, false)
			p := tr.At(tr.LAt(1900 + 30*u))
			// the measure assumes steps across the view's turn, which a
			// bend that tightens is not quite: within a seventh
			if math.Abs(p.Arm-arm) > 0.15*arm {
				t.Fatalf("arm %.0f: measured %.2f at u %.1f", arm, p.Arm, u)
			}
			if d := dist(p.Pos, want); d > 0.15*arm+0.1 {
				t.Fatalf("arm %.0f: the track is %.2f from the actor's path at u %.1f", arm, d, u)
			}
			cam := p.Camera()
			if d := dist(cam, p.Pos); math.Abs(d-p.Arm) > 1e-9 {
				t.Fatalf("the camera is %.2f from the actor, the arm %.2f", d, p.Arm)
			}
		}
		// the track is as long as the actor's path, not the camera's wider arc
		if l := tr.Length(); math.Abs(l-pathLength()) > 0.03*pathLength() {
			t.Fatalf("arm %.0f: track %.1f long, the actor's path %.1f", arm, l, pathLength())
		}
	}
}

func pathLength() float64 {
	l, prev := 0.0, path(0, false)
	for i := 1; i <= 3000; i++ {
		p := path(float64(i)/3000, false)
		l, prev = l+dist(p, prev), p
	}
	return l
}

// A route that never turns says nothing of the arm: the track is then the
// camera's path.
func TestAStraightRouteHasNoArm(t *testing.T) {
	var route []map3d.RoutePose
	for i := 0; i <= 300; i++ {
		route = append(route, map3d.RoutePose{T: float64(i) / 10, Position: [3]float64{0, 0, 7 - 0.3*float64(i)}, Forward: [3]float64{0, 0, -1}})
	}
	tr, err := NewTrack(route, nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	if p := tr.At(40); p.Arm != 0 || p.Camera() != p.Pos {
		t.Fatalf("arm %.2f on a straight route", p.Arm)
	}
}

// The camera zooms out in the water: the arm is measured where the actor
// is, not once for the route.
func TestTheArmFollowsTheStretch(t *testing.T) {
	near, far := teachArm(false, 3), teachArm(false, 9)
	var route []map3d.RoutePose
	for i := range near {
		p := near[i]
		if p.T >= 1915 {
			p = far[i]
		}
		route = append(route, p)
	}
	tr, err := NewTrack(route, []Span{{From: 1915, To: 1e9, Mode: Swim}}, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	// the route turns slowly, so the whole route's arm still weighs in
	if a, b := tr.At(tr.LAt(1905)).Arm, tr.At(tr.LAt(1925)).Arm; math.Abs(a-3) > 1.2 || math.Abs(b-9) > 1.5 {
		t.Fatalf("arm %.2f on land (3) and %.2f in the water (9)", a, b)
	}
}

// weave plays a leg and returns how far the view strayed from the author's
// at the actor's place (p90, degrees) once the start has settled, how far
// the actor got from the route at most, and the arm ratio the follower
// ended with.
func weave(t *testing.T, routeArm, gameArm float64, p Params) (float64, float64, float64, Decision) {
	t.Helper()
	tr, err := NewTrack(teachArm(false, routeArm), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	g := newGame(false, 5)
	g.arm, g.blind = gameArm, [2]float64{0, 0}
	f, err := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, p)
	if err != nil {
		t.Fatal(err)
	}
	var off []float64
	g.tick = func(g *game) {
		if g.now < 5 {
			return
		}
		pr, _ := tr.Project(g.pos, 0, 1e9)
		off = append(off, math.Abs(Wrap(g.yaw-tr.At(pr.L).Yaw)))
	}
	d, maxOff := run(t, f, g, 90)
	sort.Float64s(off)
	return off[len(off)*9/10], maxOff, f.ArmRatio(), d
}

// The follower steers by where the actor is, not by where the camera
// hangs: behind a long arm a turned view swings the camera aside, and
// steering by the camera's offset turned the view further, from one side
// to the other (2026-11-11: 13 degrees each way behind an arm of 7).
func TestFollowerDoesNotWeaveBehindALongArm(t *testing.T) {
	for _, arm := range []float64{3, 7, 14} {
		view, maxOff, ratio, d := weave(t, arm, arm, Params{})
		t.Logf("arm %.0f: view %.1f degrees off the author's at p90, the actor %.2f off the route at most, arm ratio measured %.2f", arm, view, maxOff, ratio)
		if !d.Done || d.Err != nil {
			t.Fatalf("arm %.0f: did not arrive: %+v", arm, d.Err)
		}
		if view > 5 || maxOff > 1 || math.Abs(ratio-1) > 0.2 {
			t.Fatalf("arm %.0f: the view strayed %.1f degrees from the author's at p90, the actor %.2f from the route, arm ratio %.2f",
				arm, view, maxOff, ratio)
		}
	}
}

// A player zoomed farther out or nearer in than the author: the follower
// is not told, measures the ratio from its own fixes and settles; told the
// ratio it goes by that. (An arm several times the author's swings the view
// too far before the leg has turned enough to measure it: such a leg needs
// the ratio given.)
func TestFollowerMeasuresAnotherArmThanTheAuthors(t *testing.T) {
	for _, c := range []struct{ route, game, ratio float64 }{{7, 10, 0}, {7, 4, 0}, {4, 7, 0}, {4, 7, 1.75}} {
		view, maxOff, ratio, d := weave(t, c.route, c.game, Params{ArmRatio: c.ratio})
		t.Logf("author %.0f, player %.0f, ratio given %.2f: view %.1f degrees off at p90, the actor %.2f off the route, ratio at the end %.2f",
			c.route, c.game, c.ratio, view, maxOff, ratio)
		if !d.Done || d.Err != nil {
			t.Fatalf("author %.0f, player %.0f: did not arrive: %+v", c.route, c.game, d.Err)
		}
		if want := c.game / c.route; view > 6 || maxOff > 1.5 || math.Abs(ratio-want) > 0.25*want {
			t.Fatalf("author %.0f, player %.0f, ratio given %.2f: the view strayed %.1f degrees at p90, the actor %.2f from the route, ratio %.2f (want %.2f)",
				c.route, c.game, c.ratio, view, maxOff, ratio, want)
		}
	}
}

// A recorded run's fixes measure the player's own arm, as a route's poses
// measure the author's.
func TestARecordMeasuresThePlayersArm(t *testing.T) {
	tr, err := NewTrack(teachArm(false, 4), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	g := Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}
	for _, arm := range []float64{4, 7} {
		f, _ := New(tr, g, Params{})
		rec := &Record{}
		res, err := Simulate(tr, f, g, SimOptions{Arm: arm, Record: rec, Seed: 2})
		if err != nil || !res.Arrived {
			t.Fatalf("arm %.0f: %v %+v", arm, err, res)
		}
		got, turns := rec.Arm()
		t.Logf("player's arm %.0f: measured %.2f over turns %.2f", arm, got, turns)
		if math.Abs(got-arm) > 0.25*arm {
			t.Fatalf("player's arm %.0f measured as %.2f (turns %.2f)", arm, got, turns)
		}
	}
	if a, turns := (Record{Fixes: []RecordedFix{{At: time.Unix(0, 0)}}}).Arm(); a != 0 || turns != 0 {
		t.Fatalf("a record without located fixes: arm %.2f", a)
	}
}
