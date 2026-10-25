package nav

import (
	"math"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestCoordinateParsing(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  recipe.Point
		bad   bool
	}{{"XYZ: (-12.5, +7, 3.25)", recipe.Point{X: -12.5, Y: 7, Z: 3.25}, false}, {"X: 10 Y: -2", recipe.Point{X: 10, Y: -2}, false}, {"（−1，2，3）", recipe.Point{X: -1, Y: 2, Z: 3}, false}, {"FPS 60 (1,2,3)", recipe.Point{X: 1, Y: 2, Z: 3}, false}, {"78%", recipe.Point{}, true}, {"1,2,3,4", recipe.Point{}, true}, {"", recipe.Point{}, true}} {
		t.Run(tc.input, func(t *testing.T) {
			p, e := ParseCoordinates(tc.input)
			if (e != nil) != tc.bad || !tc.bad && p != tc.want {
				t.Fatalf("got %+v, %v; want %+v", p, e, tc.want)
			}
		})
	}
	fix, ok, err := HUDCoords{ROI: "coords"}.Locate(Frame{Readings: map[string]string{"coords": "(3, 4, 5)"}})
	if err != nil || !ok || !fix.Absolute || fix.Position != (recipe.Point{X: 3, Y: 4, Z: 5}) {
		t.Fatalf("hud_coords fix %+v %v %v", fix, ok, err)
	}
	if _, _, err := (HUDCoords{ROI: "coords"}).Locate(Frame{Readings: map[string]string{"coords": "78%"}}); err == nil {
		t.Fatal("a lone number became a position")
	}
}

func TestSpatialUsesElevationAndSkipsVisited(t *testing.T) {
	index := NewSpatialIndex([]recipe.Waypoint{{ID: "high", X: 1, Z: 20}, {ID: "near", X: 3}, {ID: "next", X: 8}})
	w, ok := index.Nearest(recipe.Point{}, nil)
	if !ok || w.ID != "near" {
		t.Fatalf("nearest=%+v", w)
	}
	w, ok = index.Nearest(recipe.Point{}, map[string]bool{"near": true})
	if !ok || w.ID != "next" {
		t.Fatalf("unvisited nearest=%+v", w)
	}
}

func TestClusterPatrol(t *testing.T) {
	w := NewWaypoints([]recipe.Waypoint{
		{ID: "c1_near", X: 2, Cluster: "canyon"},
		{ID: "c2_closer", X: 6, Cluster: "river"},
		{ID: "c1_far", X: 10, Cluster: "canyon"},
	})
	if wp, _ := w.Next(recipe.Point{}); wp.ID != "c1_near" {
		t.Fatalf("expected c1_near, got %+v", wp)
	}
	// c2_closer is nearer from X=4, but cluster stickiness stays in canyon
	// until all of its spots are checked.
	w.MarkVisited("c1_near")
	if wp, _ := w.Next(recipe.Point{X: 4}); wp.ID != "c1_far" {
		t.Fatalf("cluster patrol jumped prematurely: %+v", wp)
	}
	w.MarkVisited("c1_far")
	if wp, _ := w.Next(recipe.Point{X: 4}); wp.ID != "c2_closer" {
		t.Fatalf("failed to advance to next cluster: %+v", wp)
	}
	if w.MarkVisited("unknown") || w.Remaining() != 1 || len(w.Visited()) != 2 {
		t.Fatalf("visited bookkeeping: %v remaining %d", w.Visited(), w.Remaining())
	}
}

// TestDifferentialProbing keeps the coordinate behavior the hud_coords
// localizer always had: forward probes measure the heading, a turn that
// increases the error flips the chirality, still translations become stuck,
// and strafes never rotate the estimate.
func TestDifferentialProbing(t *testing.T) {
	tr := NewTracker(TrackerConfig{StuckThreshold: .6, StuckTicks: 2, MaxSpeed: 100}, 4)
	target := recipe.Point{X: 10, Y: 10}
	now := time.Unix(100, 0)
	errNow, dist := 0.0, 0.0
	observe := func(last string, x, y float64) {
		now = now.Add(time.Second)
		tr.Observe(Fix{Position: recipe.Point{X: x, Y: y}, Absolute: true}, Observation{LastAction: last, Now: now, Target: &target, PrevError: errNow, PrevDistance: dist, ArrivalRadius: 4})
		dist = Distance(tr.Position, target)
		if tr.HeadingKnown {
			errNow = BearingError(tr.Position, tr.Heading, tr.Chirality, target)
		}
	}
	observe("", 0, 0)
	observe("move_forward_probe", 1, 0)
	if !tr.HeadingKnown || tr.Heading != 0 || math.Abs(errNow-48.0128) > .01 {
		t.Fatalf("wrong heading %+v err %.3f", tr, errNow)
	}
	observe("turn_right", 2, -1)
	if tr.Chirality != -1 || errNow >= 0 {
		t.Fatalf("failed to calibrate reversed turn: chirality %v error %v", tr.Chirality, errNow)
	}
	observe("move_forward_probe", 2, -1)
	observe("move_forward_probe", 2, -1)
	if !tr.Stuck {
		t.Fatal("stationary movement did not trigger stuck")
	}
	tr.ClearStuck()
	observe("unstuck_jump", 2, 1)
	if tr.Heading != -45 || tr.Stuck {
		t.Fatalf("strafe corrupted forward heading: %v", tr.Heading)
	}
}

func TestSpikesAndTeleports(t *testing.T) {
	tr := NewTracker(TrackerConfig{StuckThreshold: .6, StuckTicks: 2, MaxSpeed: 20}, 4)
	fix := func(x float64, sec int64) {
		tr.Observe(Fix{Position: recipe.Point{X: x}, Absolute: true}, Observation{LastAction: "move_forward_probe", Now: time.Unix(sec, 0)})
	}
	fix(0, 1)
	fix(1000, 2)
	if !tr.Noisy || tr.Position.X != 0 {
		t.Fatal("OCR spike accepted")
	}
	fix(2, 3)
	if tr.Noisy || tr.Position.X != 2 || !tr.HeadingKnown {
		t.Fatal("valid reading not restored")
	}
	fix(1000, 4)
	fix(1000, 5)
	if tr.Noisy || tr.Position.X != 1000 || tr.HeadingKnown {
		t.Fatalf("confirmed teleport must require a fresh heading probe: %+v", tr)
	}
	// Map fixes are relative and skip the plausible-speed filter.
	m := NewTracker(TrackerConfig{MaxSpeed: 1}, 4)
	m.Observe(Fix{Position: recipe.Point{X: 0}}, Observation{Now: time.Unix(1, 0)})
	m.Observe(Fix{Position: recipe.Point{X: 500}}, Observation{Now: time.Unix(2, 0)})
	if m.Noisy || m.Position.X != 500 {
		t.Fatal("relative fix filtered as a spike")
	}
}

func TestTurnCalibrationAndSpeed(t *testing.T) {
	tr := NewTracker(TrackerConfig{StuckThreshold: 1, StuckTicks: 3}, 2)
	tr.Observe(Fix{Position: recipe.Point{}, Heading: 0, HeadingKnown: true}, Observation{Now: time.Unix(1, 0)})
	// 120 px turned the measured heading by 30°: 4 px per degree, half of
	// it blended into the initial 2.
	tr.Commanded(120, 400)
	tr.Observe(Fix{Position: recipe.Point{X: 17.32, Y: 10}, Heading: 30, HeadingKnown: true}, Observation{LastAction: "turn_right", Now: time.Unix(2, 0)})
	if math.Abs(tr.Yaw.PerDegree-3) > 1e-9 {
		t.Fatalf("yaw gain %v", tr.Yaw.PerDegree)
	}
	if math.Abs(tr.Speed-20.0/400) > 1e-3 {
		t.Fatalf("speed %v", tr.Speed)
	}
	// A turn that went the wrong way leaves the gain to chirality.
	tr.Commanded(120, 0)
	tr.Observe(Fix{Position: recipe.Point{X: 17.32, Y: 10}, Heading: 10, HeadingKnown: true}, Observation{LastAction: "turn_right", Now: time.Unix(3, 0)})
	if math.Abs(tr.Yaw.PerDegree-3) > 1e-9 {
		t.Fatalf("opposite rotation changed the gain: %v", tr.Yaw.PerDegree)
	}
}

func TestGainFlipAndProgress(t *testing.T) {
	g := Gain{PerDegree: 5, AutoFlip: true}
	g.Commanded(g.Input(20))
	if g.Achieved(-18); g.Sign != -1 || g.Input(10) != -50 {
		t.Fatalf("inverted axis not learned: %+v", g)
	}
	g.Commanded(g.Input(20))
	if !g.Achieved(10) || g.PerDegree != 7.5 {
		t.Fatalf("gain after flip %+v", g)
	}
	p := Progress{Threshold: 5, Ticks: 2}
	p.Observe(100, false)
	p.Observe(80, true)
	p.Observe(78, true)
	if p.Stuck {
		t.Fatal("one slow step is not a stall")
	}
	p.Observe(77, true)
	if !p.Stuck {
		t.Fatal("two stalled thrusts did not mark stuck")
	}
	p.Clear()
	if p.Stuck {
		t.Fatal("clear left the stall")
	}
}
