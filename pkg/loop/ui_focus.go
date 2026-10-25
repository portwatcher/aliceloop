package loop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"maps"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type uiFocusState struct {
	activated bool
	scrolls   int
	rows      []string
	last      string
	seen      map[string]bool
	progress  string // Last reliable observation, used only for no-progress comparisons.
}

func (e *Engine) focusStage() (*recipe.UIGoal, string, bool) {
	if e.stageIndex >= len(e.Recipe.Stages) {
		return nil, "", false
	}
	g := e.Recipe.Stages[e.stageIndex].UI
	if g == nil || g.Focus == nil {
		return nil, "", false
	}
	roi, err := e.Recipe.ScreenTextROI(*g)
	return g, roi, err == nil
}

func (e *Engine) focusState() *uiFocusState {
	if e.ui.stage != e.stageIndex || e.ui.focus == nil {
		e.ui = uiProgress{stage: e.stageIndex, focus: &uiFocusState{seen: map[string]bool{}}}
	}
	return e.ui.focus
}

// annotateUIFocus runs only on main-tick frames. The stable observed label
// enters existing progress hashing; geometry jitter and step counters never do.
// Real completion and explicit hazards take priority over absent focus hints.
func (e *Engine) annotateUIFocus(ctx context.Context, obs *observation) error {
	g, roi, ok := e.focusStage()
	if !ok {
		return nil
	}
	state := e.Blackboard.Snapshot()
	last := state.LastAction
	if problem, _ := e.screenProblem(obs.readings, last); problem != "" || e.Recipe.Stages[e.stageIndex].Until.Match(obs.readings, last) {
		return nil
	}
	state.ROIReadings = obs.readings
	if anyGuardMatches(e.readyChoices(choicesForStage(e.Recipe.Choices, e.Recipe.Stages[e.stageIndex].ID)), state) {
		// Preserve the normal priority of guarded actions and reflexes. A
		// fallback focus action still validates its own fresh frame in perform.
		return nil
	}
	s := e.focusState()
	f, err := e.detectUIFocus(ctx, obs.img, obs.blocks[roi], *g.Focus)
	if err != nil {
		if s.activated && ctx.Err() == nil {
			// Loading can remove the old menu. Do not invent a current focus
			// or reset progress from an OCR dropout; activation cannot recur.
			obs.readings[recipe.UIFocusReading] = ""
			return nil
		}
		if evidenceErr := e.emitUIFocus(*obs, "focus observation failed: "+err.Error()); evidenceErr != nil {
			return evidenceErr
		}
		return err
	}
	obs.readings[recipe.UIFocusReading] = g.Focus.KeyHint + ":" + f.selected + " in " + strings.Join(f.rows, "|")
	s.progress = obs.readings[recipe.UIFocusReading]
	return nil
}

func (e *Engine) uiFocusAction(g recipe.UIGoal) *action {
	s := e.focusState()
	if s.activated {
		c := recipe.Choice{ID: "ui_wait:focus_result", Steps: []recipe.Step{{Action: "wait", DurationMS: 1, Timing: "exact"}}}
		return &action{choice: c, uiWait: true, scores: only(c.ID, "activation already attempted; await observed result")}
	}
	c := recipe.Choice{ID: "ui_focus:" + g.Focus.Target, Description: "Reobserve the key hint before one focus input"}
	return &action{choice: c, uiFocus: true, scores: only(c.ID, "fresh key hint and menu row")}
}

// performUIFocus re-captures before every input and binds safety, completion,
// the hint and row to that one frame. It never activates twice in a stage.
func (e *Engine) performUIFocus(ctx context.Context) (result error) {
	g, roi, ok := e.focusStage()
	if !ok {
		return fmt.Errorf("UI focus stage changed before input")
	}
	obs, err := e.perceive(ctx)
	if err != nil {
		return err
	}
	if e.Bus != nil {
		obs.png, err = focusEvidencePNG(obs)
		if err != nil {
			return err
		}
	}
	defer func() {
		if result != nil && !errors.Is(result, errStageSatisfied) {
			result = errors.Join(result, e.emitUIFocus(obs, "fresh focus input stopped: "+result.Error()))
		}
	}()
	if err := e.checkScreenFrame(ctx, obs.img, obs.png, obs.readings, obs.blocks); err != nil {
		return err
	}
	state := e.Blackboard.Snapshot()
	if e.Recipe.Stages[e.stageIndex].Until.Match(obs.readings, state.LastAction) {
		return errStageSatisfied
	}
	if err := e.checkUIRequirement(*g, obs.readings); err != nil {
		return err
	}
	f, err := e.detectUIFocus(ctx, obs.img, obs.blocks[roi], *g.Focus)
	if err != nil {
		return err
	}
	s := e.focusState()
	if s.activated {
		return fmt.Errorf("UI focus was already activated")
	}
	if len(s.rows) > 0 && !slices.Equal(s.rows, f.rows) {
		return fmt.Errorf("UI focus menu changed before completion")
	}
	if avoided(g.Focus.Target, g.Avoid) || avoided(f.selected, g.Avoid) {
		return fmt.Errorf("UI focus row is excluded by avoid")
	}
	if s.last != "" && s.last != f.selected && s.seen[f.selected] {
		return fmt.Errorf("UI focus cycled back to an earlier row")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	activate := f.selected == strings.TrimSpace(g.Focus.Target)
	if !activate && s.scrolls >= g.Focus.MaxSteps {
		return fmt.Errorf("UI focus exhausted %d scroll steps", g.Focus.MaxSteps)
	}
	s.rows, s.last, s.seen[f.selected] = append([]string(nil), f.rows...), f.selected, true
	obs.readings[recipe.UIFocusReading] = g.Focus.KeyHint + ":" + f.selected
	if err := e.emitUIFocus(obs, fmt.Sprintf("current %s key hint %v selects %s at (%d,%d,%d,%d)", g.Focus.KeyHint, f.keyBox, f.selected, f.rowBox.X, f.rowBox.Y, f.rowBox.W, f.rowBox.H)); err != nil {
		return err
	}
	e.noteUITap("focus " + f.selected)
	if activate {
		s.activated = true
		return e.Runner.Execute(ctx, recipe.Choice{ID: "ui_focus_activate", Steps: []recipe.Step{{Action: "key_tap", Key: g.Focus.KeyHint}}})
	}
	s.scrolls++
	return e.Runner.Execute(ctx, recipe.Choice{ID: "ui_focus_scroll", Steps: []recipe.Step{{Action: "wheel", DY: g.Focus.ScrollDY, Timing: "exact"}}})
}

func (e *Engine) emitUIFocus(obs observation, message string) error {
	if e.Bus == nil {
		return nil
	}
	frame, err := focusEvidencePNG(obs)
	if err != nil {
		return err
	}
	state := e.Blackboard.Snapshot()
	state.ROIReadings = maps.Clone(obs.readings)
	e.emit("ui_focus", message, &state, nil, frame)
	return nil
}

func focusEvidencePNG(obs observation) ([]byte, error) {
	frame := append([]byte(nil), obs.png...)
	if len(frame) == 0 {
		var buf bytes.Buffer
		if err := png.Encode(&buf, obs.img); err != nil {
			return nil, fmt.Errorf("encode UI focus evidence: %w", err)
		}
		frame = buf.Bytes()
	}
	return frame, nil
}
