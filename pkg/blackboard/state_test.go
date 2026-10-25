package blackboard

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestNavigationViewAndStuckReading(t *testing.T) {
	b := New(recipe.Navigation{ArrivalRadius: 4, StuckTicks: 2})
	s := b.Observe(map[string]string{"prompt": ""}, time.Unix(1, 0))
	if s.Tick != 1 || s.Navigation != nil || s.ROIReadings[recipe.StuckReading] != "" {
		t.Fatalf("fresh state %+v", s)
	}
	wp := recipe.Waypoint{ID: "cube", X: 10}
	s = b.SetNavigation(nav.View{Position: recipe.Point{X: 2}, PositionKnown: true, Heading: 0, HeadingKnown: true, Chirality: -1, Waypoint: &wp, Remaining: 3, Distance: 8, AngleError: 12, Stuck: true, Status: nav.Status{Target: "waypoints", TargetID: "cube"}})
	if !s.IsStuck || s.ROIReadings[recipe.StuckReading] != "stuck" || s.ChiralitySign != -1 || s.ActiveWaypoint.ID != "cube" || s.Navigation.TargetID != "cube" {
		t.Fatalf("navigation view not stored: %+v", s)
	}
	s.ActiveWaypoint.ID = "changed"
	s.ROIReadings["changed"] = "yes"
	if b.Snapshot().ActiveWaypoint.ID != "cube" || b.Snapshot().ROIReadings["changed"] != "" {
		t.Fatal("snapshot shares mutable state")
	}
	b.SetLastAction("unstuck_jump")
	if b.Snapshot().IsStuck {
		t.Fatal("unstuck did not clear the flag")
	}
	// Motion stillness after moving choices is a separate stuck signal.
	b.ObserveMotion(true, true)
	if s = b.ObserveMotion(true, true); !s.IsStuck {
		t.Fatal("still view after moves did not mark stuck")
	}
	b.ClearStuck()
	if b.Snapshot().IsStuck {
		t.Fatal("ClearStuck left the flag")
	}
	b.ClearNavigation()
	if b.Snapshot().Navigation != nil {
		t.Fatal("navigation summary survived the end of the leg")
	}
}

func TestCompactTacticalContext(t *testing.T) {
	b := New(recipe.Navigation{ArrivalRadius: 4})
	s := b.Observe(map[string]string{"center_prompt": strings.Repeat("text", 1000)}, time.Unix(1, 0))
	s.RemainingWaypoints = 3000
	s.Navigation = &nav.Status{Localizer: "map_marker", Target: "map_poi", TargetID: strings.Repeat("x", 100), Units: "map_px"}
	text := BuildTacticalStateJSON(s)
	var m map[string]any
	if json.Unmarshal([]byte(text), &m) != nil || len(text) > 1100 || m["waypoints"] != nil {
		t.Fatalf("unbounded tactical state (%d bytes): %s", len(text), text)
	}
	if m["remaining_waypoints"] != float64(3000) || m["navigation"].(map[string]any)["units"] != "map_px" {
		t.Fatalf("navigation context lost: %s", text)
	}
	s.UI = &UIState{Goal: "传送到秘境", Path: []string{"来源", "传送"}}
	for i := 0; i < 40; i++ {
		s.UI.Candidates = append(s.UI.Candidates, UICandidate{ID: "ui_tap", Text: strings.Repeat("字", 60)})
	}
	text = BuildTacticalStateJSON(s)
	if json.Unmarshal([]byte(text), &m) != nil || len(m["ui"].(map[string]any)["candidates"].([]any)) != 24 || len(text) > 4096 {
		t.Fatalf("UI context unbounded (%d bytes)", len(text))
	}
}

func TestTextBlockLookup(t *testing.T) {
	b := New(recipe.Navigation{})
	b.SetBlocks(map[string][]bridge.TextBlock{
		"menu": {
			{Text: "Single Challenge", Confidence: 0.75, X: 100, Y: 200, W: 80, H: 40},
			{Text: "Single Challenge", Confidence: 0.96, X: 300, Y: 400, W: 120, H: 50},
		},
		"other": {{Text: "Claim Rewards", Confidence: 0.91, X: 500, Y: 600, W: 100, H: 40}},
	})
	tb, ok := b.FindTextBlock("challenge", "menu")
	if !ok || tb.X != 300 || tb.Confidence != 0.96 {
		t.Fatalf("unexpected text block match: %+v %v", tb, ok)
	}
	if _, ok := b.FindTextBlock("rewards", "menu"); ok {
		t.Fatal("matched text block outside target ROI")
	}
	if tb, ok := b.FindTextBlock("claim", ""); !ok || tb.X != 500 {
		t.Fatalf("global text block lookup failed: %+v %v", tb, ok)
	}
	if blocks := b.Blocks("menu"); len(blocks) != 2 {
		t.Fatalf("blocks of one ROI: %+v", blocks)
	}
}
