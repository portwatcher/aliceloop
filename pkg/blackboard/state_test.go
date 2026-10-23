package blackboard

import (
	"encoding/json"
	"math"
	"strings"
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
func TestNavigationObservations(t *testing.T) {
	nav := recipe.Navigation{ArrivalRadius: 4, StuckThresholdDist: .6, StuckTicks: 2, Waypoints: []recipe.Waypoint{{ID: "target", X: 10, Y: 10}}}
	b := New(nav, 100)
	now := time.Unix(100, 0)
	observe := func(x, y float64) WorldState {
		now = now.Add(time.Second)
		p := recipe.Point{X: x, Y: y}
		return b.Observe(&p, nil, now)
	}
	observe(0, 0)
	b.SetLastAction("move_forward_probe")
	s := observe(1, 0)
	if !s.HeadingKnown || s.Heading != 0 || math.Abs(s.AngleErrorDeg-48.0128) > .01 {
		t.Fatalf("wrong heading %+v", s)
	}
	b.SetLastAction("turn_right")
	s = observe(2, -1)
	if s.ChiralitySign != -1 || s.AngleErrorDeg >= 0 {
		t.Fatalf("failed to calibrate reversed turn %+v", s)
	}
	b.SetLastAction("move_forward_probe")
	observe(2, -1)
	s = observe(2, -1)
	if !s.IsStuck {
		t.Fatal("stationary movement did not trigger stuck")
	}
	b.SetLastAction("unstuck_jump_fly")
	if b.Snapshot().IsStuck {
		t.Fatal("unstuck did not reset counter")
	}
	s = observe(2, 1)
	if s.Heading != -45 {
		t.Fatalf("strafe corrupted forward heading: %v", s.Heading)
	}
	s.ROIReadings["changed"] = "yes"
	if b.Snapshot().ROIReadings["changed"] != "" {
		t.Fatal("snapshot shares mutable readings")
	}
}
func TestCoordinateSpikeAndCompactContext(t *testing.T) {
	nav := recipe.Navigation{ArrivalRadius: 4, StuckThresholdDist: .6, StuckTicks: 2}
	for i := 0; i < 3000; i++ {
		nav.Waypoints = append(nav.Waypoints, recipe.Waypoint{ID: strings.Repeat("a", 40) + string(rune(0x100+i)), X: float64(i)})
	}
	b := New(nav, 20)
	p := recipe.Point{}
	b.Observe(&p, nil, time.Unix(1, 0))
	b.SetLastAction("move_forward_probe")
	p.X = 1000
	s := b.Observe(&p, map[string]string{"center_prompt": strings.Repeat("text", 1000)}, time.Unix(2, 0))
	if !s.Noisy || s.Position.X != 0 {
		t.Fatal("OCR spike accepted")
	}
	p.X = 2
	s = b.Observe(&p, nil, time.Unix(3, 0))
	if s.Noisy || s.Position.X != 2 {
		t.Fatal("valid reading not restored")
	}
	p.X = 1000
	b.Observe(&p, nil, time.Unix(4, 0))
	s = b.Observe(&p, nil, time.Unix(5, 0))
	if s.Noisy || s.Position.X != 1000 || s.HeadingKnown {
		t.Fatalf("confirmed teleport must require a fresh heading probe: %+v", s)
	}
	text := BuildTacticalStateJSON(s)
	var m map[string]any
	if json.Unmarshal([]byte(text), &m) != nil || len(text) > 1100 || m["waypoints"] != nil {
		t.Fatalf("unbounded tactical state (%d bytes): %s", len(text), text)
	}
	if m["remaining_waypoints"] != float64(3000) {
		t.Fatal("route count lost")
	}
}
