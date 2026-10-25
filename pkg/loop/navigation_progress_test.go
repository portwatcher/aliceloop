package loop

import (
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestNavigationProgressWithStaticWorldText(t *testing.T) {
	r := displacementMapRecipe()
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StageTimeoutMS: 120000, UnknownScreenMS: 10000, StopOnly: true}
	e := &Engine{Recipe: r}
	e.nav, _ = newNavLoop(r)
	e.nav.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	e.resetEscalation()
	readings := map[string]string{"screen": "unchanged world labels"}
	state := blackboard.WorldState{ROIReadings: readings}
	for i := 0; i < 9; i++ {
		e.nav.observed = true
		e.nav.view = nav.View{PositionKnown: true, Position: recipe.Point{X: float64(i * 5)}}
		if problem, _ := e.detectProblem(state, readings, time.Unix(int64(i), 0), 0, nil); problem != "" {
			t.Fatalf("fresh measured movement stopped at %d: %s", i, problem)
		}
		e.noteExecuted(recipe.Choice{ID: "move_forward_probe", Moves: true}, true)
	}
}

func TestNavigationStallIgnoresNoiseMetadataAndAlternatingInputs(t *testing.T) {
	for _, mode := range []string{"stationary", "cached", "noisy", "jitter"} {
		t.Run(mode, func(t *testing.T) {
			r := displacementMapRecipe()
			r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StageTimeoutMS: 120000, UnknownScreenMS: 10000, StopOnly: true}
			e := &Engine{Recipe: r}
			e.nav, _ = newNavLoop(r)
			e.nav.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
			e.resetEscalation()
			for i := 0; i <= 3; i++ {
				readings := map[string]string{"screen": strings.Repeat("noise", i+1)}
				e.nav.observed = i == 0 || mode != "cached"
				e.nav.view = nav.View{PositionKnown: true, Status: nav.Status{Fixes: i + 1, YawPxPerDegree: float64(i + 4)}}
				if i > 0 && mode == "noisy" {
					e.nav.view.Noisy, e.nav.view.Position.X = true, float64(i*10)
				}
				if mode == "jitter" {
					e.nav.view.Position.X = float64(i%2) * .1
				}
				problem, _ := e.detectProblem(blackboard.WorldState{ROIReadings: readings}, readings, time.Unix(int64(i), 0), 0, nil)
				if i == 3 {
					if !strings.Contains(problem, "no observable change after 3") {
						t.Fatalf("stationary navigation bypassed its stop: %q", problem)
					}
				} else if problem != "" {
					t.Fatalf("stopped early: %s", problem)
				}
				e.noteExecuted(recipe.Choice{ID: []string{"move_forward_probe", "turn_left"}[i%2], Moves: true}, true)
			}
		})
	}
}
