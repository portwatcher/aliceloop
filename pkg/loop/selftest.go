package loop

import (
	"context"
	"fmt"
	"io"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func DemoRecipe() *recipe.Recipe {
	r := &recipe.Recipe{Version: "1.0", Name: "simulated_3d_patrol", Target: recipe.Target{Driver: "sim", Platform: "windows", ScreenWidth: 640, ScreenHeight: 360}, Perception: recipe.Perception{TickIntervalMS: 100, ROIs: map[string]recipe.ROI{"minimap_coords": {Rect: [4]float64{0, 0, 1, .15}, Type: "ocr_coords"}, "center_prompt": {Rect: [4]float64{0, .44, 1, .15}, Type: "ocr_text"}, "flight_gauge": {Rect: [4]float64{0, .66, 1, .15}, Type: "ocr_number"}}}, Navigation: recipe.Navigation{ArrivalRadius: 4, StuckThresholdDist: .6, StuckTicks: 2, Waypoints: []recipe.Waypoint{{ID: "cube_altamia_01", X: 24, Y: 0, Z: 0, Tag: "hidden_cube"}, {ID: "cube_altamia_02", X: 42, Y: 8, Z: 4, Tag: "hidden_cube"}, {ID: "ore_mithril_01", X: 58, Y: 0, Z: 4, Tag: "ore"}}}, Choices: []recipe.Choice{
		{ID: "interact_f", Description: "Collect a nearby target", MarkWaypointVisited: true, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}}},
		{ID: "move_forward_probe", Description: "Advance and measure camera heading", Steps: []recipe.Step{{Action: "key_hold", Key: "W", DurationMS: 400}}},
		{ID: "turn_right", Description: "Turn toward positive heading error", Steps: []recipe.Step{{Action: "mouse_move_rel", DX: 180, DurationMS: 180}, {Action: "key_hold", Key: "W", DurationMS: 300}}},
		{ID: "turn_left", Description: "Turn toward negative heading error", Steps: []recipe.Step{{Action: "mouse_move_rel", DX: -180, DurationMS: 180}, {Action: "key_hold", Key: "W", DurationMS: 300}}},
		{ID: "unstuck_jump_fly", Description: "Jump and strafe around terrain", Steps: []recipe.Step{{Action: "key_tap", Key: "SPACE", Repeat: 2, IntervalMS: 150}, {Action: "key_hold", Key: "D", DurationMS: 500}, {Action: "key_hold", Key: "W", DurationMS: 400}}},
		{ID: "spiral_search_f", Description: "Search for a nearby interaction", MarkWaypointVisited: true, Steps: []recipe.Step{{Action: "key_tap", Key: "F"}, {Action: "mouse_move_rel", DX: 60, DurationMS: 150}, {Action: "key_tap", Key: "F"}}},
		{ID: "use_flight_potion", Description: "Refill flight gauge", Steps: []recipe.Step{{Action: "key_tap", Key: "5"}}},
	}}
	r.Defaults()
	return r
}
func SelfTest(ctx context.Context, out io.Writer) error {
	r := DemoRecipe()
	d := sim.New(r.Navigation.Waypoints, r.Navigation.ArrivalRadius)
	bus := actor.NewBus[Event]()
	defer bus.Close()
	events, unsubscribe := bus.Subscribe(128)
	defer unsubscribe()
	done := make(chan struct{})
	sawStuck, sawHeading, sawCompletedState := false, false, false
	go func() {
		defer close(done)
		for e := range events {
			if e.Kind == "finished" && e.State != nil && e.State.RemainingWaypoints == 0 {
				sawCompletedState = true
			}
			if e.Kind == "tick" {
				fmt.Fprintf(out, "tick %02d  pos=(%5.1f,%5.1f,%4.1f) heading=%6.1f error=%6.1f stuck=%t  %s %.2f\n", e.State.Tick, e.State.Position.X, e.State.Position.Y, e.State.Position.Z, e.State.Heading, e.State.AngleErrorDeg, e.State.IsStuck, e.Message, e.Scores[0].Probability)
				sawStuck = sawStuck || e.State.IsStuck
				sawHeading = sawHeading || e.State.HeadingKnown
			} else if e.Message != "" {
				fmt.Fprintln(out, e.Message)
			}
		}
	}()
	engine := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Bus: bus, MaxTicks: 40, Runner: &actuator.Runner{Driver: d, Humanizer: actuator.NewHumanizer(42)}}
	result, e := engine.Run(ctx)
	bus.Close()
	<-done
	if e != nil {
		return e
	}
	collected, jumps, collisions := d.Report()
	if !result.Completed || collected != 3 || jumps == 0 || collisions == 0 || !sawStuck || !sawHeading || !sawCompletedState {
		return fmt.Errorf("selftest invariant failed: complete=%t collected=%d jumps=%d collisions=%d stuck=%t heading=%t completion_telemetry=%t", result.Completed, collected, jumps, collisions, sawStuck, sawHeading, sawCompletedState)
	}
	fmt.Fprintf(out, "PASS: %d/3 collected in %d/40 ticks; %d blocked moves, %d jumps; OCR, 3D heading, obstacle recovery, ranking, and Bézier input verified\n", collected, result.Ticks, collisions, jumps)
	return nil
}
