package loop

import (
	"context"
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) screenPolicy() recipe.Escalation {
	if e.esc.perStage != nil {
		return e.esc.cfg
	}
	cfg := e.Recipe.Escalation.Effective()
	if e.NoRecovery {
		cfg.StopOnly = true
	}
	return cfg
}

// screenProblem only evaluates explicitly declared screen conditions and the
// legacy exception cues. It never updates progress clocks or interprets an
// absent ordinary screen feature as a request for user intervention.
func (e *Engine) screenProblem(readings map[string]string, lastAction string) (string, bool) {
	cfg := e.screenPolicy()
	for _, a := range cfg.Anomalies {
		if a.NeedsUser && a.When.Match(readings, lastAction) {
			return "anomaly " + a.ID, true
		}
	}
	if strings.Contains(strings.ToLower(readings["center_prompt"]), "captcha") {
		return "captcha", true
	}
	for _, a := range cfg.Anomalies {
		if !a.NeedsUser && a.When.Match(readings, lastAction) {
			return "anomaly " + a.ID, false
		}
	}
	if text := strings.TrimSpace(readings["exception"]); text != "" {
		return "exception: " + text, false
	}
	return "", false
}

func (e *Engine) hasScreenChecks() bool {
	_, exception := e.Recipe.Perception.ROIs["exception"]
	_, prompt := e.Recipe.Perception.ROIs["center_prompt"]
	return exception || prompt || len(e.screenPolicy().Anomalies) > 0
}

// checkScreenFrame reuses the caller's freshly captured frame and readings.
// Terminal safety conditions remain active during map macros and reflexes;
// ordinary recoverable exceptions do not recursively interrupt recovery.
func (e *Engine) checkScreenFrame(ctx context.Context, img image.Image, png []byte, readings map[string]string, blocks map[string][]bridge.TextBlock) error {
	if !e.hasScreenChecks() {
		return nil
	}
	if readings == nil {
		readings = map[string]string{}
	}
	state := blackboard.WorldState{}
	if e.Blackboard != nil {
		state = e.Blackboard.Snapshot()
	}
	read := func(name string) (string, error) {
		if text, ok := readings[name]; ok {
			return text, nil
		}
		roi, ok := e.Recipe.Perception.ROIs[name]
		if !ok || !roiInStage(roi, e.Recipe.Stages, e.stageIndex) {
			readings[name] = ""
			return "", nil
		}
		text, boxes, err := e.recognizeROI(ctx, img, name, roi, e.templates)
		readings[name] = text
		if blocks != nil {
			blocks[name] = boxes
		}
		return text, err
	}
	// Read safety predicates first even if a recoverable anomaly appears
	// earlier in the recipe. A broad ordinary guard cannot mask needs_user.
	cfg := e.screenPolicy()
	for _, needsUser := range []bool{true, false} {
		for _, a := range cfg.Anomalies {
			if a.NeedsUser != needsUser {
				continue
			}
			matched, err := matchLiveCondition(a.When, readings, state.LastAction, read)
			if err != nil {
				return err
			}
			if matched && needsUser {
				return e.observedScreenError("anomaly "+a.ID, true, readings, png, state)
			}
		}
		if needsUser {
			text, err := read("center_prompt")
			if err != nil {
				return err
			}
			if strings.Contains(strings.ToLower(text), "captcha") {
				return e.observedScreenError("captcha", true, readings, png, state)
			}
		}
	}
	if _, err := read("exception"); err != nil {
		return err
	}
	problem, needsUser := e.screenProblem(readings, state.LastAction)
	if problem == "" {
		return nil
	}
	return e.observedScreenError(problem, needsUser, readings, png, state)
}

func (e *Engine) observedScreenError(problem string, needsUser bool, readings map[string]string, png []byte, state blackboard.WorldState) error {
	state.ROIReadings = make(map[string]string, len(readings))
	for name, value := range readings {
		state.ROIReadings[name] = value
	}
	png = append([]byte(nil), png...)
	if needsUser {
		e.emit("log", "stopped for user: "+problem, &state, nil, png)
		return fmt.Errorf("user action required: %s", problem)
	}
	if e.screenPolicy().StopOnly {
		e.emit("log", "stopped without recovery: "+problem, &state, nil, png)
		return fmt.Errorf("stopped without recovery (stop_only): %s", problem)
	}
	if e.inInterrupt {
		return nil
	}
	return fmt.Errorf("%w: %s", errMacroInterrupted, problem)
}
