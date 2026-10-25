package nav

import (
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func ground(t *testing.T) Steering {
	s, err := NewSteering("", recipe.Controls{YawPxPerDegree: 5})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func steps(c Command) []recipe.Step { return c.Choice.Steps }

func TestGroundSteering(t *testing.T) {
	g := ground(t)
	sit := func(v View) Situation {
		v.Status.Target = recipe.TargetMapPOI
		return Situation{View: v, ArrivalRadius: 10, Yaw: Gain{PerDegree: 5}}
	}
	cmd, ok := g.Next(sit(View{PositionKnown: true}))
	if !ok || cmd.Choice.ID != "move_forward_probe" || steps(cmd)[0].Key != "W" || steps(cmd)[0].DurationMS != 400 || cmd.WalkMS != 400 || !cmd.Choice.Moves {
		t.Fatalf("unknown heading must probe: %+v", cmd)
	}
	cmd, _ = g.Next(sit(View{PositionKnown: true, HeadingKnown: true, AngleError: 60}))
	if cmd.Choice.ID != "turn_right" || steps(cmd)[0].DX != 300 || steps(cmd)[1].Key != "W" || cmd.YawPx != 300 {
		t.Fatalf("proportional right turn: %+v", cmd)
	}
	cmd, _ = g.Next(sit(View{PositionKnown: true, HeadingKnown: true, AngleError: -179}))
	if cmd.Choice.ID != "turn_left" || steps(cmd)[0].DX != -750 {
		t.Fatalf("turn clamps to 150°: %+v", cmd)
	}
	s := sit(View{PositionKnown: true, HeadingKnown: true, AngleError: 5, Distance: 210, DistanceKnown: true})
	s.Speed = .1
	cmd, _ = g.Next(s)
	if cmd.Choice.ID != "move_forward_probe" || steps(cmd)[0].DurationMS != 1500 {
		t.Fatalf("long walk is capped: %+v", cmd)
	}
	s.View.Distance = 30
	if cmd, _ = g.Next(s); steps(cmd)[0].DurationMS != 200 {
		t.Fatalf("walk scaled to the remaining distance: %+v", steps(cmd))
	}
	cmd, _ = g.Next(sit(View{PositionKnown: true, HeadingKnown: true, Stuck: true}))
	if cmd.Choice.ID != "unstuck_jump" || steps(cmd)[0].Key != "SPACE" || steps(cmd)[0].Repeat != 2 {
		t.Fatalf("stuck must jump: %+v", cmd)
	}
	if _, ok := g.Next(Situation{View: View{PositionKnown: true, HeadingKnown: true}, Arrived: true}); ok {
		t.Fatal("steered after arrival")
	}
	hidden := sit(View{})
	hidden.View.Status.Target = recipe.TargetHUDMarker
	if cmd, _ = g.Next(hidden); cmd.Choice.ID != "search_marker" || steps(cmd)[0].DX != 300 {
		t.Fatalf("hidden HUD marker must be searched for: %+v", cmd)
	}
	if search := g.(Ground).Search(sit(View{})); search.Choice.ID != "spiral_search_nav" || steps(search)[0].DX != 225 {
		t.Fatalf("arrival search %+v", search)
	}
}

func TestRecipeChoicesOverrideSynthesizedMacros(t *testing.T) {
	recipeTurn := recipe.Choice{ID: "turn_right", Steps: []recipe.Step{{Action: "mouse_move_rel", DX: 180}}}
	unstuck := recipe.Choice{ID: "unstuck_jump_fly", Steps: []recipe.Step{{Action: "key_tap", Key: "SPACE"}}}
	climb := recipe.Choice{ID: "fly_up", Steps: []recipe.Step{{Action: "key_hold", Key: "SPACE", DurationMS: 500}}}
	override := func(id string) (recipe.Choice, bool) {
		for _, c := range []recipe.Choice{recipeTurn, unstuck, climb} {
			if c.ID == id || (id[len(id)-1] == '_' && len(c.ID) > len(id) && c.ID[:len(id)] == id) {
				return c, true
			}
		}
		return recipe.Choice{}, false
	}
	g := ground(t)
	s := Situation{View: View{PositionKnown: true, HeadingKnown: true, AngleError: 40}, Yaw: Gain{PerDegree: 5}, Override: override}
	if cmd, _ := g.Next(s); cmd.Choice.ID != "turn_right" || cmd.Synthesized || cmd.YawPx != 0 || steps(cmd)[0].DX != 180 {
		t.Fatalf("recipe turn ignored: %+v", cmd)
	}
	s.View.Stuck = true
	if cmd, _ := g.Next(s); cmd.Choice.ID != "unstuck_jump_fly" {
		t.Fatalf("recipe unstuck ignored: %+v", cmd)
	}
	s.View.Stuck, s.View.Elevation = false, 12
	if cmd, _ := g.Next(s); cmd.Choice.ID != "fly_up" {
		t.Fatalf("elevation rule ignored: %+v", cmd)
	}
}

func TestFree6DOFSteering(t *testing.T) {
	f, err := NewSteering(recipe.SteeringFree6DOF, recipe.Controls{YawPxPerDegree: 4, TurnToleranceDeg: 6})
	if err != nil {
		t.Fatal(err)
	}
	visible := func(bearing, pitch float64) Situation {
		return Situation{View: View{AngleError: bearing, Pitch: pitch, Distance: 900, DistanceKnown: true, Status: Status{BearingKnown: true}}, Yaw: Gain{PerDegree: 4}, Pitch: Gain{PerDegree: 4}, Roll: Gain{PerDegree: 10}}
	}
	if cmd, _ := f.Next(Situation{Yaw: Gain{PerDegree: 4}}); cmd.Choice.ID != "search_marker" {
		t.Fatalf("hidden marker: %+v", cmd)
	}
	cmd, _ := f.Next(visible(10, -5))
	if cmd.Choice.ID != "aim_marker" || steps(cmd)[0].DX != 40 || steps(cmd)[0].DY != 20 || cmd.PitchInput != -20 {
		t.Fatalf("aim servo: %+v", cmd)
	}
	s := visible(1, 2)
	s.Speed = .5
	cmd, _ = f.Next(s)
	if cmd.Choice.ID != "thrust_forward" || steps(cmd)[0].Key != "W" || cmd.WalkMS != 1440 {
		t.Fatalf("thrust once centered: %+v", cmd)
	}
	s.View.Stuck = true
	if cmd, _ = f.Next(s); cmd.Choice.ID != "unstuck_reverse" || steps(cmd)[0].Key != "S" {
		t.Fatalf("stalled readout must reverse: %+v", cmd)
	}
	// With roll keys bound, a marker far to the right rolls onto the
	// vertical axis first; one straight above is pitched toward.
	rolled, _ := NewSteering(recipe.SteeringFree6DOF, recipe.Controls{RollLeft: "Q", RollRight: "E", TurnToleranceDeg: 6})
	cmd, _ = rolled.Next(visible(30, 2))
	if cmd.Choice.ID != "roll_right" || steps(cmd)[0].Key != "E" || math.Abs(cmd.RollMS-float64(steps(cmd)[0].DurationMS)) > 1 {
		t.Fatalf("roll onto the axis: %+v", cmd)
	}
	cmd, _ = rolled.Next(visible(-30, -2))
	if cmd.Choice.ID != "roll_right" {
		t.Fatalf("a marker low-left rolls toward the lower axis: %+v", cmd)
	}
	cmd, _ = rolled.Next(visible(-30, 2))
	if cmd.Choice.ID != "roll_left" || steps(cmd)[0].Key != "Q" {
		t.Fatalf("upper-left rolls left: %+v", cmd)
	}
	if cmd, _ = rolled.Next(visible(2, 40)); cmd.Choice.ID != "aim_marker" {
		t.Fatalf("on-axis marker is pitched toward: %+v", cmd)
	}
}
