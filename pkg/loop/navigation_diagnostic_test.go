package loop

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func navigationDiagnosticEngine() (*Engine, time.Time) {
	r := MapWalkRecipe()
	r.Escalation = &recipe.Escalation{UnknownScreenMS: 10000, StageTimeoutMS: 120000, NoChangeRepeats: 3, StopOnly: true}
	e := &Engine{Recipe: r, Realtime: true}
	e.nav, _ = newNavLoop(r)
	e.resetEscalation()
	at := time.Unix(1000, 0)
	e.esc.stageKey, e.esc.stageStart, e.esc.lastKnown = r.Stages[0].ID, at, at
	return e, at
}

func TestNavigationFailureRetainsSpecificReasonOverUnknownTimer(t *testing.T) {
	e, at := navigationDiagnosticEngine()
	const reason = "uncovered target pixels do not match the directly observed target"
	problem, needsUser := e.detectProblemAfterNavigation(blackboard.WorldState{}, nil, at.Add(15*time.Second), 0, nil, reason)
	if problem != reason || needsUser {
		t.Fatalf("specific navigation diagnosis lost: %q user=%t", problem, needsUser)
	}
	if problem, _ := e.detectProblemAfterNavigation(blackboard.WorldState{}, nil, at.Add(15*time.Second), 0, nil, ""); !strings.Contains(problem, "no known screen feature") {
		t.Fatalf("actual unknown screen ignored: %q", problem)
	}
}

func TestNavigationReasonNeverBypassesSafetyOrProgressStops(t *testing.T) {
	for _, mode := range []string{"anomaly", "captcha", "no-change", "stage-timeout"} {
		t.Run(mode, func(t *testing.T) {
			e, at := navigationDiagnosticEngine()
			readings := map[string]string{}
			now, want := at.Add(15*time.Second), ""
			switch mode {
			case "anomaly":
				e.esc.cfg.Anomalies = []recipe.Anomaly{{ID: "verification", When: recipe.Condition{ROI: "screen", Contains: "verify"}, NeedsUser: true}}
				readings["screen"], want = "verify", "anomaly verification"
			case "captcha":
				readings["center_prompt"], want = "captcha", "captcha"
			case "no-change":
				e.esc.lastExecChoice, e.esc.lastExecHash, e.esc.noChange = "forward", e.observationHash(readings), 2
				want = "no observable change after 3"
			case "stage-timeout":
				now, want = at.Add(121*time.Second), "exceeded 120000ms"
			}
			problem, _ := e.detectProblemAfterNavigation(blackboard.WorldState{ROIReadings: readings}, readings, now, 0, nil, "target missing")
			if !strings.Contains(problem, want) {
				t.Fatalf("%s bypassed: %q", mode, problem)
			}
		})
	}
}

func TestKnownScreenUsesCaptureTimeNotExpensiveRecognitionCompletion(t *testing.T) {
	e, at := navigationDiagnosticEngine()
	e.worldObservedAt = at
	readings := map[string]string{"screen": "known"}
	state := blackboard.WorldState{ROIReadings: readings}
	choices := []recipe.Choice{{When: &recipe.Condition{ROI: "screen", Equals: "known"}}}
	if problem, _ := e.detectProblem(state, readings, at.Add(12*time.Second), 0, choices); !strings.Contains(problem, "no known screen feature") {
		t.Fatalf("old world frame refreshed at recognition completion: %q", problem)
	}
	// The accepted map was captured later than the world frame, but before
	// costly matching finished. Its actual timestamp keeps four seconds age.
	e.nav.observed, e.nav.observedAt = true, at.Add(8*time.Second)
	if problem, _ := e.detectProblem(state, readings, at.Add(12*time.Second), 0, nil); problem != "" || !e.esc.lastKnown.Equal(e.nav.observedAt) {
		t.Fatalf("fresh map capture ignored: %q known=%s", problem, e.esc.lastKnown)
	}
	e.nav.observed = false
	if problem, _ := e.detectProblem(state, readings, at.Add(19*time.Second), 0, nil); !strings.Contains(problem, "no known screen feature") {
		t.Fatalf("cached map extended deadline: %q", problem)
	}
	e.nav.observed, e.nav.observedAt = true, at.Add(30*time.Second)
	if problem, _ := e.detectProblem(state, readings, at.Add(19*time.Second), 0, nil); !strings.Contains(problem, "no known screen feature") {
		t.Fatalf("future timestamp extended deadline: %q", problem)
	}
}

func TestDelayedFirstObservationStillCountsAgainstStageLimit(t *testing.T) {
	e, at := navigationDiagnosticEngine()
	e.esc.stageKey, e.worldObservedAt = "", at
	problem, _ := e.detectProblemAfterNavigation(blackboard.WorldState{}, nil, at.Add(121*time.Second), 0, nil, "target missing")
	if !strings.Contains(problem, "exceeded 120000ms") {
		t.Fatalf("first observation computation bypassed stage bound: %q", problem)
	}
}

type timestampMapDriver struct {
	*sim.MapWorld
	captures   []time.Time
	mapCapture int
}

func (d *timestampMapDriver) KeyTap(ctx context.Context, key string) error {
	if key == "ESC" {
		d.mapCapture = len(d.captures) - 1
	}
	return d.MapWorld.KeyTap(ctx, key)
}

func (d *timestampMapDriver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	img, png, err := d.MapWorld.Screencap(ctx)
	d.captures = append(d.captures, time.Now())
	return img, png, err
}

func TestNavigationTimestampComesFromMapCaptureNotWorldOrClose(t *testing.T) {
	r := MapWalkRecipe()
	w, templates := NewMapWalkWorld()
	d := &timestampMapDriver{MapWorld: w}
	ctx := context.Background()
	if err := d.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	e := &Engine{Recipe: r, Driver: d, Realtime: true, templates: templates, names: sortedROINames(r), mapOnly: r.MapOnlyROIs(), Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{Driver: d, Humanizer: actuator.NewHumanizer(1)}}
	e.nav, _ = newNavLoop(r)
	e.configureInterrupts(templates)
	obs, err := e.perceive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, problem, err := e.observeNavigation(ctx, obs, obs.capturedAt); err != nil || problem != "" {
		t.Fatalf("problem=%s err=%v", problem, err)
	}
	if d.mapCapture < 2 || len(d.captures) <= d.mapCapture+1 || !e.nav.observed || e.nav.observedAt.Before(d.captures[d.mapCapture]) || !e.nav.observedAt.Before(d.captures[d.mapCapture+1]) || !e.nav.observedAt.After(obs.capturedAt) {
		t.Fatalf("timestamp=%s captures=%v observed=%t", e.nav.observedAt, d.captures, e.nav.observed)
	}
	if _, problem, err := e.observeNavigation(ctx, obs, time.Now()); err != nil || problem != "" || e.nav.observed || !e.nav.observedAt.IsZero() {
		t.Fatalf("cached fix retained fresh timestamp: problem=%s err=%v observed=%t time=%s", problem, err, e.nav.observed, e.nav.observedAt)
	}
}
