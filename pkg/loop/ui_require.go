package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) checkUIRequirement(g recipe.UIGoal, readings map[string]string) error {
	if g.Require == nil {
		return nil
	}
	matched, err := g.Require.EvaluateInputGuard(readings, e.Recipe.Perception.ROIs)
	if err != nil {
		return fmt.Errorf("ui.require: %w", err)
	}
	if !matched {
		return fmt.Errorf("ui.require is false on the current frame")
	}
	return nil
}

// performRequiredUITap treats the selected action as intent, not coordinates.
// Safety, completion, eligibility and final geometry all use this one capture.
// No further capture or model request is made between authorization and input.
func (e *Engine) performRequiredUITap(ctx context.Context, a *action, g recipe.UIGoal) (result error) {
	obs, err := e.perceive(ctx)
	if err != nil {
		return err
	}
	obs.png, err = focusEvidencePNG(obs)
	if err != nil {
		return err
	}
	defer func() {
		if result != nil && !errors.Is(result, errStageSatisfied) {
			e.emitInputGuard("UI input stopped: "+result.Error(), obs.readings, obs.png)
		}
	}()
	if err := e.checkScreenFrame(ctx, obs.img, obs.png, obs.readings, obs.blocks); err != nil {
		return err
	}
	state := e.Blackboard.Snapshot()
	if e.Recipe.Stages[e.stageIndex].Until.Match(obs.readings, state.LastAction) {
		return errStageSatisfied
	}
	if err := e.checkUIRequirement(g, obs.readings); err != nil {
		return err
	}
	roi, err := e.Recipe.ScreenTextROI(g)
	if err != nil {
		return err
	}
	var current *action
	switch {
	case g.Selector != nil:
		state.ROIReadings = obs.readings
		var reason string
		current, reason, err = e.uiSelectorAction(ctx, state, g, roi, obs.png)
		if err != nil {
			return err
		}
		if current == nil {
			return fmt.Errorf("fresh UI selector: %s", reason)
		}
	case len(g.Path) > 0:
		c, ok := pathCandidate(uiCandidates(obs.blocks[roi], g.Avoid), g.Path)
		if !ok {
			return fmt.Errorf("no UI path label on the authorized current frame")
		}
		if _, err := uniqueTextBlock(c.block.Text, []bridge.TextBlock{c.block}, obs.img.Bounds()); err != nil {
			return err
		}
		current = uiTap(c, 1, "fresh authorized path label")
	default:
		// A ranked intent may outlive its frame. Relocate only that exact text,
		// refusing vanished/duplicate targets instead of ranking another action.
		normalize := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
		want := normalize(a.block.Text)
		var matches []bridge.TextBlock
		for _, b := range obs.blocks[roi] {
			if normalize(b.Text) == want && !avoided(b.Text, g.Avoid) {
				b.Text = want
				matches = append(matches, b)
			}
		}
		b, err := uniqueTextBlock(want, matches, obs.img.Bounds())
		if err != nil {
			return err
		}
		b.Text = a.block.Text // Keep the selected intent's public history ID.
		current = uiTap(uiCandidate{block: b}, 1, "fresh authorized selected text")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	*a = *current
	b := a.block
	e.noteUITap(b.Text)
	return e.Runner.TapCaptured(ctx, b.X+b.W/2, b.Y+b.H/2)
}
