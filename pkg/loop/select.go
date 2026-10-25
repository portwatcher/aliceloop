package loop

import (
	"context"
	"errors"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// action is what one tick decided to do: a recipe or steering macro, or a
// tap on a screen text block.
type action struct {
	choice  recipe.Choice
	scores  []decider.ScoredChoice
	command *nav.Command
	block   *bridge.TextBlock
	uiWait  bool
	uiFocus bool
}

// errStaleDecision skips a tick whose ranked guard no longer holds.
var errStaleDecision = errors.New("stale decision")

func only(id, reason string) []decider.ScoredChoice {
	return []decider.ScoredChoice{{ChoiceID: id, Probability: 1, Reason: reason}}
}

// decide picks the tick's action. Ordered tasks run as listed. Reflexes and
// matching guards come first. Without a trigger, an active navigation leg
// steers locally until it arrives, a UI leg taps the screen text that serves
// its goal, and anything else goes to the decider.
func (e *Engine) decide(ctx context.Context, state blackboard.WorldState, choices []recipe.Choice, png []byte) (*action, string, error) {
	r := e.Recipe
	if state.NextTask != "" {
		for _, c := range r.Choices {
			if c.ID == state.NextTask {
				return &action{choice: c, scores: only(c.ID, "next ordered task")}, "", nil
			}
		}
		return nil, "", fmt.Errorf("no choice matches the current observation")
	}
	eligible := e.eligibleChoices(e.readyChoices(choices), state)
	triggered := len(eligible) > 0 && eligible[0].When != nil
	if !triggered {
		if _, _, ok := e.nav.active(e.stageIndex); ok {
			if cmd, ok := e.nav.command(eligible, false); ok {
				return &action{choice: cmd.Choice, command: &cmd, scores: only(cmd.Choice.ID, "steering")}, "", nil
			}
			// Arrived without the stage's cue: look around for it.
			if len(r.Stages) > 0 && len(eligible) == 0 {
				if cmd, ok := e.nav.command(eligible, true); ok {
					return &action{choice: cmd.Choice, command: &cmd, scores: only(cmd.Choice.ID, "search on arrival")}, "", nil
				}
			}
		}
		if e.stageIndex < len(r.Stages) && r.Stages[e.stageIndex].UI != nil {
			return e.uiAction(ctx, state, eligible, png)
		}
	}
	if len(eligible) == 0 {
		return nil, "", fmt.Errorf("no choice matches the current observation")
	}
	scores, err := e.rank(ctx, blackboard.BuildTacticalStateJSON(state), eligible, png)
	if err != nil {
		return nil, "", err
	}
	var chosen recipe.Choice
	for _, c := range eligible {
		if c.ID == scores[0].ChoiceID {
			chosen = c
			break
		}
	}
	// Cloud ranking can outlive the observed UI. Reject a guarded action
	// whose prerequisites changed while waiting; the next tick observes again.
	if len(eligible) > 1 && e.competeGuards() && chosen.When != nil {
		matched, err := e.Runner.EvaluateCondition(ctx, *chosen.When)
		if err != nil {
			return nil, "", err
		}
		if !matched {
			e.emit("log", "discarded stale decision: "+chosen.ID, &state, nil, nil)
			return nil, "", errStaleDecision
		}
	}
	return &action{choice: chosen, scores: scores}, "", nil
}

// rank asks the decider, executing a single candidate locally.
func (e *Engine) rank(ctx context.Context, tactical string, choices []recipe.Choice, png []byte) ([]decider.ScoredChoice, error) {
	if len(choices) == 1 {
		return only(choices[0].ID, "only eligible action"), nil
	}
	var scores []decider.ScoredChoice
	var err error
	if visual, ok := e.Decider.(decider.VisualDecider); ok {
		scores, err = visual.RankVisualChoices(ctx, tactical, e.Recipe.Knowledge.GameRules, choices, png)
	} else {
		scores, err = e.Decider.RankChoices(ctx, tactical, e.Recipe.Knowledge.GameRules, choices)
	}
	if err != nil {
		return nil, err
	}
	return decider.Normalize(scores, choices)
}

// perform executes the action: a tap on a text block's center, or a macro.
func (e *Engine) perform(ctx context.Context, a *action) error {
	if a.uiFocus {
		return e.performUIFocus(ctx)
	}
	if b := a.block; b != nil {
		if e.stageIndex < len(e.Recipe.Stages) {
			if g := e.Recipe.Stages[e.stageIndex].UI; g != nil && g.Require != nil {
				return e.performRequiredUITap(ctx, a, *g)
			}
		}
		e.noteUITap(b.Text)
		return e.Runner.TapCaptured(ctx, b.X+b.W/2, b.Y+b.H/2)
	}
	if a.uiWait {
		e.ui.label = "waiting for path"
		e.ui.repeats++
	}
	return e.Runner.Execute(ctx, a.choice)
}
