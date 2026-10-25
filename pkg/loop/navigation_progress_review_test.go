package loop

import (
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func navigationProgressReviewEngine(t *testing.T) *Engine {
	t.Helper()
	r := displacementMapRecipe()
	r.Stages[0].Navigate.StuckThreshold = 1
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
	e := &Engine{Recipe: r}
	var err error
	e.nav, err = newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	e.nav.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	e.resetEscalation()
	return e
}

func navigationProgressReviewTick(e *Engine, tick int, fresh bool, x float64) string {
	e.nav.observed = fresh
	e.nav.view = nav.View{PositionKnown: true, Position: recipe.Point{X: x}}
	readings := map[string]string{"screen": "static world labels"}
	problem, _ := e.detectProblem(blackboard.WorldState{ROIReadings: readings}, readings, time.Unix(int64(tick), 0), 0, nil)
	if problem == "" {
		e.noteExecuted(recipe.Choice{ID: "move_forward_probe", Moves: true}, true)
	}
	return problem
}

func TestNavigationProgressReviewAccumulatesSmallMovesWithoutDrift(t *testing.T) {
	e := navigationProgressReviewEngine(t)
	for i, x := range []float64{0, .4, .8, 1.2, 1.6, 2, 2.4} {
		if problem := navigationProgressReviewTick(e, i, true, x); problem != "" {
			t.Fatalf("real cumulative movement stopped at %d: %s", i, problem)
		}
	}
	if e.esc.lastExecNavigation.view.Position.X != 2.4 || e.esc.noChange != 0 {
		t.Fatalf("baseline drifted on unproven movement: %+v", e.esc.lastExecNavigation)
	}
}

func TestNavigationProgressReviewDropoutDoesNotRediscoverSameFix(t *testing.T) {
	e := navigationProgressReviewEngine(t)
	for i, fresh := range []bool{true, false, true, false} {
		problem := navigationProgressReviewTick(e, i, fresh, 0)
		if i < 3 && problem != "" || i == 3 && !strings.Contains(problem, "no observable change after 3") {
			t.Fatalf("tick %d fresh=%v: %q", i, fresh, problem)
		}
	}
}

func TestNavigationProgressReviewHUDEvidenceAndAngleWrap(t *testing.T) {
	before := navigationProgress{active: true, valid: true, hud: true, leg: "flight", threshold: 1,
		view: nav.View{AngleError: 179.5, DistanceKnown: true, Distance: 20}}
	for _, tc := range []struct {
		name string
		edit func(*navigationProgress)
		want bool
	}{
		{"small wrap", func(p *navigationProgress) { p.view.AngleError = -179.5 }, false},
		{"real turn", func(p *navigationProgress) { p.view.AngleError = -177 }, true},
		{"pitch", func(p *navigationProgress) { p.view.Pitch = 3 }, true},
		{"distance", func(p *navigationProgress) { p.view.Distance = 18 }, true},
		{"distance missing", func(p *navigationProgress) { p.view.DistanceKnown, p.view.Distance = false, 0 }, false},
		{"metadata", func(p *navigationProgress) { p.view.Status.Fixes, p.view.Status.YawPxPerDegree = 100, 100 }, false},
		{"stale movement", func(p *navigationProgress) { p.valid, p.view.Distance = false, 10 }, false},
		{"different leg", func(p *navigationProgress) { p.leg, p.view.Distance = "next", 10 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := before
			tc.edit(&after)
			if got := navigationChanged(before, after); got != tc.want {
				t.Fatalf("changed=%v want=%v before=%+v after=%+v", got, tc.want, before, after)
			}
		})
	}
}
