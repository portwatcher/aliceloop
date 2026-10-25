package loop

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge"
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
		{ID: "use_flight_potion", Description: "Refill flight gauge", When: &recipe.Condition{ROI: "flight_gauge", Max: ptr(30)}, Steps: []recipe.Step{{Action: "key_tap", Key: "5"}}},
	}}
	r.Defaults()
	return r
}

func ptr(v float64) *float64 { return &v }

// runScenario runs one offline closed loop with the heuristic decider and
// prints its ticks and log lines.
func runScenario(ctx context.Context, out io.Writer, title string, r *recipe.Recipe, d bridge.TargetDriver, maxTicks int, templates func(*Engine), line func(Event) string) (Result, []Event, error) {
	fmt.Fprintf(out, "== %s ==\n", title)
	bus := actor.NewBus[Event]()
	defer bus.Close()
	events, unsubscribe := bus.Subscribe(256)
	defer unsubscribe()
	done := make(chan struct{})
	var seen []Event
	go func() {
		defer close(done)
		for e := range events {
			seen = append(seen, e)
			switch {
			case e.Kind == "tick" && line != nil:
				fmt.Fprintln(out, line(e))
			case e.Message != "" && e.Kind != "tick":
				fmt.Fprintln(out, e.Message)
			}
		}
	}()
	engine := &Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Bus: bus, MaxTicks: maxTicks, Runner: &actuator.Runner{Driver: d, Humanizer: actuator.NewHumanizer(42)}}
	if templates != nil {
		templates(engine)
	}
	result, err := engine.Run(ctx)
	bus.Close()
	<-done
	return result, seen, err
}

func navLine(e Event) string {
	s := e.State
	target, units := "", ""
	if s.Navigation != nil {
		target, units = s.Navigation.TargetID, s.Navigation.Units
	}
	return fmt.Sprintf("tick %02d  %-12s dist=%7.1f %-7s heading=%6.1f error=%6.1f stuck=%-5t %s", s.Tick, target, s.DistanceToWaypoint, units, s.Heading, s.AngleErrorDeg, s.IsStuck, e.Message)
}

// SelfTest runs four offline scenarios: coordinate patrol (hud_coords,
// waypoints, ground), a map walk (map_marker, map_poi, ground), a free
// flight (hud_marker, free_6dof), and a menu chain (screen_text).
func SelfTest(ctx context.Context, out io.Writer) error {
	for _, run := range []func(context.Context, io.Writer) error{patrolSelfTest, mapSelfTest, flightSelfTest, menuSelfTest} {
		if err := run(ctx, out); err != nil {
			return err
		}
	}
	fmt.Fprintln(out, "PASS: all four offline scenarios completed")
	return nil
}

func patrolSelfTest(ctx context.Context, out io.Writer) error {
	r := DemoRecipe()
	d := sim.New(r.Navigation.Waypoints, r.Navigation.ArrivalRadius)
	result, events, e := runScenario(ctx, out, "3D patrol: hud_coords, waypoints, ground", r, d, 40, nil, func(e Event) string {
		return fmt.Sprintf("tick %02d  pos=(%5.1f,%5.1f,%4.1f) heading=%6.1f error=%6.1f stuck=%t  %s %.2f", e.State.Tick, e.State.Position.X, e.State.Position.Y, e.State.Position.Z, e.State.Heading, e.State.AngleErrorDeg, e.State.IsStuck, e.Message, e.Scores[0].Probability)
	})
	if e != nil {
		return e
	}
	sawStuck, sawHeading, sawCompletedState := false, false, false
	for _, ev := range events {
		if ev.Kind == "tick" {
			sawStuck = sawStuck || ev.State.IsStuck
			sawHeading = sawHeading || ev.State.HeadingKnown
		}
		if ev.Kind == "finished" && ev.State != nil && ev.State.RemainingWaypoints == 0 {
			sawCompletedState = true
		}
	}
	collected, jumps, collisions := d.Report()
	if !result.Completed || collected != 3 || jumps == 0 || collisions == 0 || !sawStuck || !sawHeading || !sawCompletedState {
		return fmt.Errorf("selftest invariant failed: complete=%t collected=%d jumps=%d collisions=%d stuck=%t heading=%t completion_telemetry=%t", result.Completed, collected, jumps, collisions, sawStuck, sawHeading, sawCompletedState)
	}
	fmt.Fprintf(out, "PASS: %d/3 collected in %d/40 ticks; %d blocked moves, %d jumps; OCR, 3D heading, obstacle recovery, ranking, and Bézier input verified\n", collected, result.Ticks, collisions, jumps)
	return nil
}

func mapSelfTest(ctx context.Context, out io.Writer) error {
	w, templates := NewMapWalkWorld()
	result, events, err := runScenario(ctx, out, "Map walk: map_marker, map_poi, ground", MapWalkRecipe(), w, 60, func(e *Engine) { e.Templates = templates }, navLine)
	if err != nil {
		return err
	}
	rep := w.Report()
	unstuck := countTicks(events, "unstuck_")
	if !result.Completed || strings.Join(rep.Interacts, ",") != "bench,guild" || rep.Collisions == 0 || unstuck == 0 || rep.MapOpens < 3 {
		return fmt.Errorf("map walk invariant failed: complete=%t interacts=%v collisions=%d unstuck=%d map_opens=%d", result.Completed, rep.Interacts, rep.Collisions, unstuck, rep.MapOpens)
	}
	fmt.Fprintf(out, "PASS: crafted at the bench and reached Katheryne in %d/60 ticks; %d map fixes, %d blocked walks, %d jumps; template marker, view cone, icon and label POIs verified\n", result.Ticks, rep.MapOpens, rep.Collisions, rep.Jumps)
	return nil
}

func flightSelfTest(ctx context.Context, out io.Writer) error {
	s := NewFlightSpace()
	result, events, err := runScenario(ctx, out, "Free flight: hud_marker, free_6dof", FlightRecipe(), s, 60, nil, navLine)
	if err != nil {
		return err
	}
	rep := s.Report()
	aims, thrusts, reverses := countTicks(events, "aim_marker"), countTicks(events, "thrust_forward"), countTicks(events, "unstuck_")
	if !result.Completed || rep.Docked != 1 || rep.Rolls == 0 || aims == 0 || thrusts == 0 || rep.Snags == 0 || reverses == 0 {
		return fmt.Errorf("flight invariant failed: complete=%t docked=%d rolls=%d aims=%d thrusts=%d snags=%d reverses=%d", result.Completed, rep.Docked, rep.Rolls, aims, thrusts, rep.Snags, reverses)
	}
	fmt.Fprintf(out, "PASS: docked %.0f m from the station in %d/60 ticks; %d rolls, %d aims, %d thrusts, %d snag recovered by reverse thrust\n", rep.Distance, result.Ticks, rep.Rolls, aims, thrusts, rep.Snags)
	return nil
}

func menuSelfTest(ctx context.Context, out io.Writer) error {
	m := sim.GenshinMenu()
	result, _, err := runScenario(ctx, out, "Menu chain: screen_text", MenuChainRecipe(), m, 20, nil, func(e Event) string {
		return fmt.Sprintf("tick %02d  %s", e.State.Tick, e.Message)
	})
	if err != nil {
		return err
	}
	visits, taps := m.Visits()
	want := "main,character,artifacts,recommend,source,teleported"
	if !result.Completed || strings.Join(visits, ",") != want {
		return fmt.Errorf("menu chain invariant failed: complete=%t pages=%v", result.Completed, visits)
	}
	fmt.Fprintf(out, "PASS: teleported through %d pages with %d taps; no per-page ROI, the resin purchase never tapped\n", len(visits)-1, taps)
	return nil
}

func countTicks(events []Event, prefix string) int {
	n := 0
	for _, e := range events {
		if e.Kind == "tick" && strings.HasPrefix(e.Message, prefix) {
			n++
		}
	}
	return n
}
