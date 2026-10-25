package loop

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestMenuWaitEscalationUsesCapturedStableScreen(t *testing.T) {
	data, err := os.ReadFile("testdata/ui_wait_page_ocr.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Width, Height int
		Frames        []struct {
			Action   string
			Blocks   []bridge.TextBlock
			Readings map[string]string
		}
	}
	if err = json.Unmarshal(data, &captured); err != nil {
		t.Fatal(err)
	}
	if len(captured.Frames) < 4 {
		t.Fatal("missing captured no-progress frames")
	}
	r := MenuChainRecipe()
	r.Stages[0].UI = nil // ordinary guarded/wait macros, not UI tap choices
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
	for name := range captured.Frames[0].Readings {
		if _, ok := r.Perception.ROIs[name]; !ok {
			r.Perception.ROIs[name] = recipe.ROI{Type: "ocr_number"}
		}
	}
	e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{FrameSize: image.Pt(captured.Width, captured.Height)}}
	e.resetEscalation()
	for i, frame := range captured.Frames[:4] {
		readings := map[string]string{"screen": string(rune('a' + i))}
		for key, value := range frame.Readings {
			readings[key] = value
		}
		e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": frame.Blocks})
		state := e.Blackboard.Observe(readings, time.Unix(int64(i), 0))
		problem, _ := e.detectProblem(state, readings, time.Unix(int64(i+1), 0), 0, nil)
		if i == 3 {
			if !strings.Contains(problem, "no observable change after 3 executions") {
				t.Fatalf("wait did not stop: %s", problem)
			}
			if _, err = e.escalate(context.Background(), problem, false, "", nil, state, i); err == nil || !strings.Contains(err.Error(), "stop_only") {
				t.Fatalf("did not stop locally: %v", err)
			}
			break
		}
		if problem != "" {
			t.Fatalf("premature stop %d: %s", i, problem)
		}
		// Changing choice IDs must not manufacture progress on the same page.
		e.noteExecuted(recipe.Choice{ID: string(rune('a'+i)) + "_wait"}, true)
	}
}

func TestMenuProgressPreservesOtherReadingsAndNavigation(t *testing.T) {
	r := MenuChainRecipe()
	r.Perception.ROIs["quantity"] = recipe.ROI{Type: "ocr_number"}
	r.Stages[0].UI.Path = []string{"Crafting menu"}
	r.Escalation = &recipe.Escalation{NoChangeRepeats: 3, StopOnly: true}
	e := &Engine{Recipe: r, Blackboard: blackboard.New(r.Navigation), Runner: &actuator.Runner{FrameSize: image.Pt(800, 600)}}
	e.resetEscalation()
	blocks := []bridge.TextBlock{{Text: "Crafting menu", Confidence: .99, X: 30, Y: 30, W: 200, H: 24}}
	for i := 0; i < 7; i++ {
		e.Blackboard.SetBlocks(map[string][]bridge.TextBlock{"screen": blocks})
		readings := map[string]string{"screen": "unchanged menu", "quantity": string(rune('1' + i))}
		state := e.Blackboard.Observe(readings, time.Unix(int64(i), 0))
		if problem, _ := e.detectProblem(state, readings, time.Unix(int64(i+1), 0), 0, nil); problem != "" {
			t.Fatalf("changed numeric ROI considered stalled: %s", problem)
		}
		if action, problem, err := e.uiAction(context.Background(), state, nil, nil); err != nil || action == nil || problem != "" {
			t.Fatalf("UI guard ignored numeric progress: %v %s", err, problem)
		}
		e.noteUITap("Crafting menu")
		e.noteExecuted(recipe.Choice{ID: "craft"}, true)
	}
	// A navigation stage must use actual navigation observations, never a
	// stable HUD text signature that could remain unchanged while moving.
	r.Stages[0].Navigate = &recipe.NavigateGoal{}
	if _, _, used := e.menuProgressObservation(map[string]string{"screen": "HUD"}); used {
		t.Fatal("navigation used a menu signature")
	}
}
