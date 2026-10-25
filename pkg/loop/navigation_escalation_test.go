package loop

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestFreshNavigationFixesKeepGuardlessLegKnown(t *testing.T) {
	mapWorld, templates := NewMapWalkWorld()
	coordinateRecipe := DemoRecipe()
	for _, tc := range []struct {
		name  string
		r     *recipe.Recipe
		d     bridge.TargetDriver
		setup func(*Engine)
	}{
		{"map", MapWalkRecipe(), mapWorld, func(e *Engine) { e.Templates = templates }},
		{"coordinates", coordinateRecipe, sim.New(coordinateRecipe.Navigation.Waypoints, coordinateRecipe.Navigation.ArrivalRadius), nil},
		{"HUD marker", FlightRecipe(), NewFlightSpace(), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Simulated ticks are one second apart, so the second guardless
			// navigation tick would previously trip this timer despite its fix.
			tc.r.Escalation = &recipe.Escalation{UnknownScreenMS: 500, StopOnly: true}
			result, _, err := runScenario(context.Background(), io.Discard, tc.name, tc.r, tc.d, 80, tc.setup, nil)
			if err != nil || !result.Completed || result.Ticks < 3 {
				t.Fatalf("fresh navigation treated as unknown: result=%+v err=%v", result, err)
			}
		})
	}
}

func TestCachedMapFixDoesNotRefreshKnownScreen(t *testing.T) {
	r := MapWalkRecipe()
	r.Escalation = &recipe.Escalation{UnknownScreenMS: 1000, StopOnly: true}
	n, err := newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	n.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	frame := nav.Frame{Blocks: map[string][]bridge.TextBlock{
		"map_player": {{X: 20, Y: 20, W: 10, H: 10}},
		"bench_icon": {{X: 80, Y: 20, W: 10, H: 10}},
	}}
	if problem := n.observeMapFrame(frame, "", time.Unix(1, 0)); problem != "" {
		t.Fatal(problem)
	}
	e := &Engine{Recipe: r, nav: n, Blackboard: blackboard.New(r.Navigation)}
	e.resetEscalation()
	n.observed = true
	e.detectProblem(e.Blackboard.SetNavigation(n.view), nil, time.Unix(1, 0), 0, nil)
	state, problem, err := e.observeNavigation(context.Background(), observation{}, time.Unix(3, 0))
	if err != nil || problem != "" || !state.PositionKnown {
		t.Fatalf("cached view missing: %s %v %+v", problem, err, state)
	}
	if problem, _ = e.detectProblem(state, nil, time.Unix(3, 0), 0, nil); !strings.Contains(problem, "no known screen feature") {
		t.Fatalf("old map fix kept unknown screen alive: %q", problem)
	}
}

func TestNavigationKnownRequiresFreshAcceptedFixInActiveLeg(t *testing.T) {
	r := DemoRecipe()
	r.Perception.MaxPlausibleSpeed = 1
	n, err := newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Recipe: r, nav: n, Blackboard: blackboard.New(r.Navigation)}
	observe := func(second int64, readings map[string]string) {
		t.Helper()
		if _, problem, err := e.observeNavigation(context.Background(), observation{readings: readings}, time.Unix(second, 0)); err != nil || problem != "" {
			t.Fatalf("observe: %s %v", problem, err)
		}
	}
	observe(1, map[string]string{"minimap_coords": "(0,0,0)"})
	if !n.observed {
		t.Fatal("valid fix was not recognized")
	}
	observe(2, map[string]string{"minimap_coords": "(1000,0,0)"})
	if n.observed || !n.view.Noisy {
		t.Fatal("rejected jump counted as a known screen")
	}
	observe(3, nil)
	if n.observed || !n.view.PositionKnown {
		t.Fatal("missing fix counted from cached position")
	}
	r.Stages = []recipe.Stage{{ID: "menu"}}
	n.observed = true
	observe(4, map[string]string{"minimap_coords": "(0,0,0)"})
	if n.observed {
		t.Fatal("inactive leg counted as a known screen")
	}
}
