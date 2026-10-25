package loop

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func displacementMapRecipe() *recipe.Recipe {
	r := MapWalkRecipe()
	r.Navigation.Map.Cone = nil
	r.Navigation.Map.Heading = recipe.MapHeadingDisplacement
	roi := r.Perception.ROIs["map_player"]
	roi.Rotations = 4
	r.Perception.ROIs["map_player"] = roi
	return r
}

func TestDisplacementMapWalkIgnoresStaticMarkerOrientation(t *testing.T) {
	r := displacementMapRecipe()
	w, templates := NewMapWalkWorld()
	w.Cone = false
	// The simulator draws a fixed marker even when the camera turns. Its
	// rotation matches are valid for location, but false as camera headings.
	result, events, err := runScenario(context.Background(), io.Discard, "displacement heading", r, w, 80, func(e *Engine) { e.Templates = templates }, nil)
	if err != nil || !result.Completed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	var firstFix, firstCommand, rotated bool
	for _, event := range events {
		if event.Kind == "map_fix" && event.State != nil {
			rotated = rotated || strings.Contains(event.State.ROIReadings["map_player"], " rot ")
			if !firstFix {
				firstFix = true
				if event.State.HeadingKnown {
					t.Fatal("first map invented heading from the fixed marker")
				}
			}
		}
		if event.Kind == "tick" && !firstCommand {
			firstCommand = true
			if event.Message != "move_forward_probe" {
				t.Fatalf("first command %q; short heading probe required", event.Message)
			}
		}
	}
	if !rotated || !firstFix || !firstCommand || strings.Join(w.Report().Interacts, ",") != "bench,guild" {
		t.Fatalf("missing rotated-location/probe/arrival evidence: %+v", w.Report())
	}
}

func TestDisplacementMapBlockedProbeKeepsHeadingUnknown(t *testing.T) {
	r := displacementMapRecipe()
	n, err := newNavLoop(r)
	if err != nil {
		t.Fatal(err)
	}
	n.startLeg(r.Stages[0].ID, r.Stages[0].Navigate)
	frame := nav.Frame{Blocks: map[string][]bridge.TextBlock{
		"map_player": {{X: 20, Y: 20, W: 10, H: 10}},
		"bench_icon": {{X: 80, Y: 20, W: 10, H: 10}},
	}, Readings: map[string]string{"map_player": "match 0.99 at 20,20 rot 120"}}
	last := ""
	for i := 0; i <= r.Navigation.StuckTicks; i++ {
		if problem := n.observeMapFrame(frame, last, time.Unix(int64(i+1), 0)); problem != "" {
			t.Fatal(problem)
		}
		if n.view.HeadingKnown || n.view.Status.Arrived {
			t.Fatalf("blocked probe invented progress: %+v", n.view)
		}
		cmd, ok := n.command(nil, false)
		if !ok {
			t.Fatal("missing bounded probe or stuck response")
		}
		if i < r.Navigation.StuckTicks {
			if cmd.Choice.ID != "move_forward_probe" || cmd.WalkMS != r.Navigation.Controls.Effective().ProbeMS {
				t.Fatalf("unbounded heading probe: %+v", cmd)
			}
		} else if !n.view.Stuck || cmd.Choice.ID != "unstuck_jump" {
			t.Fatalf("blocked probes escaped stuck detection: %+v %+v", n.view, cmd)
		}
		n.executed(cmd.Choice, &cmd)
		last = cmd.Choice.ID
	}
}
