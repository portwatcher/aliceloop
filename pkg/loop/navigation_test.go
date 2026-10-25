package loop

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// TestMapWalkProbesHeadingWithoutACone covers games whose map shows only the
// marker: the first command is a forward probe, and the heading comes from
// the marker's displacement between two map fixes.
func TestMapWalkProbesHeadingWithoutACone(t *testing.T) {
	r := MapWalkRecipe()
	r.Navigation.Map.Cone = nil
	w, templates := NewMapWalkWorld()
	w.Cone = false
	result, events, err := runScenario(context.Background(), io.Discard, "no cone", r, w, 80, func(e *Engine) { e.Templates = templates }, nil)
	if err != nil || !result.Completed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	var first string
	for _, e := range events {
		if e.Kind == "tick" {
			first = e.Message
			break
		}
	}
	if first != "move_forward_probe" {
		t.Fatalf("first command %q; heading must be probed", first)
	}
	if got := strings.Join(w.Report().Interacts, ","); got != "bench,guild" {
		t.Fatalf("interactions %s", got)
	}
}

func TestMapThatNeverOpensGoesToEscalation(t *testing.T) {
	r := MapWalkRecipe()
	r.Navigation.Map.Opened = recipe.Condition{ROI: "map_title", Contains: "never shown"}
	w, templates := NewMapWalkWorld()
	_, _, err := runScenario(context.Background(), io.Discard, "closed map", r, w, 5, func(e *Engine) { e.Templates = templates }, nil)
	if err == nil || !strings.Contains(err.Error(), "the map did not open") {
		t.Fatalf("err=%v", err)
	}
}

// TestSynthesizedGroundSteering runs the coordinate patrol with no movement
// choices in the recipe: probes, proportional turns and the unstuck jump are
// synthesized from the default key bindings, and the simulator's reversed
// yaw is learned through chirality.
func TestSynthesizedGroundSteering(t *testing.T) {
	r := DemoRecipe()
	var kept []recipe.Choice
	for _, c := range r.Choices {
		switch c.ID {
		case "interact_f", "spiral_search_f", "use_flight_potion":
			kept = append(kept, c)
		}
	}
	r.Choices = kept
	result, events, err := runScenario(context.Background(), io.Discard, "synthesized", r, sim.New(r.Navigation.Waypoints, r.Navigation.ArrivalRadius), 80, nil, nil)
	if err != nil || !result.Completed || len(result.Visited) != 3 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if countTicks(events, "unstuck_jump") == 0 || countTicks(events, "turn_") == 0 {
		t.Fatal("synthesized unstuck and turn macros were not used")
	}
}

// TestFlightWithoutRollKeys servos with yaw and pitch alone.
func TestFlightWithoutRollKeys(t *testing.T) {
	r := FlightRecipe()
	r.Navigation.Controls.RollLeft, r.Navigation.Controls.RollRight = "", ""
	s := NewFlightSpace()
	result, events, err := runScenario(context.Background(), io.Discard, "no roll", r, s, 80, nil, nil)
	if err != nil || !result.Completed || s.Report().Docked != 1 {
		t.Fatalf("result=%+v err=%v report=%+v", result, err, s.Report())
	}
	if countTicks(events, "roll_") != 0 || s.Report().Rolls != 0 {
		t.Fatal("rolled without roll bindings")
	}
}

func TestNavigationValidation(t *testing.T) {
	for name, mutate := range map[string]func(*recipe.Recipe){
		"poi without map localizer": func(r *recipe.Recipe) { r.Navigation.Localizer = recipe.LocalizerNone; r.Navigation.Map = nil },
		"player not a template":     func(r *recipe.Recipe) { r.Navigation.Map.Player = "map_labels" },
		"label POI without text":    func(r *recipe.Recipe) { r.Stages[2].Navigate.Text = "" },
		"waypoint stage target":     func(r *recipe.Recipe) { r.Stages[0].Navigate.Target = recipe.TargetWaypoints },
		"free flight to a map POI":  func(r *recipe.Recipe) { r.Navigation.Steering = recipe.SteeringFree6DOF },
		"one roll key":              func(r *recipe.Recipe) { r.Navigation.Controls.RollLeft = "Q" },
		"map steps wait": func(r *recipe.Recipe) {
			r.Navigation.Map.Open = append(r.Navigation.Map.Open, recipe.Step{Action: "wait_until"})
		},
	} {
		r := MapWalkRecipe()
		mutate(r)
		if err := r.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := MapWalkRecipe().Validate(); err != nil {
		t.Fatal(err)
	}
	r := FlightRecipe()
	r.Navigation.HUDMarker.Marker = "dock_prompt"
	if r.Validate() == nil {
		t.Error("an OCR ROI accepted as the HUD marker")
	}
}
