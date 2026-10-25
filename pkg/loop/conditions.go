package loop

import (
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func (e *Engine) competeGuards() bool {
	d, ok := e.Decider.(decider.GuardCompetitor)
	return ok && d.CompeteGuards()
}

func (e *Engine) eligibleChoices(choices []recipe.Choice, state blackboard.WorldState) []recipe.Choice {
	if !e.competeGuards() {
		return eligibleChoices(choices, state)
	}
	var matched, unguarded []recipe.Choice
	var completion *recipe.Choice
	for _, c := range choices {
		if c.When == nil {
			unguarded = append(unguarded, c)
			continue
		}
		if !c.When.Match(state.ROIReadings, state.LastAction) {
			continue
		}
		if c.Reflex {
			return []recipe.Choice{c}
		}
		if c.Complete && completion == nil {
			copy := c
			completion = &copy
		}
		matched = append(matched, c)
	}
	if completion != nil {
		return []recipe.Choice{*completion}
	}
	if len(matched) > 0 {
		return matched
	}
	return unguarded
}

func choicesForStage(choices []recipe.Choice, stage string) []recipe.Choice {
	var out []recipe.Choice
	for _, c := range choices {
		if c.Stage == "" || c.Stage == stage {
			out = append(out, c)
		}
	}
	return out
}

// Matching triggers run in recipe order, with reflexes first. Only unguarded
// choices reach the tactical model when no trigger matches.
func eligibleChoices(choices []recipe.Choice, state blackboard.WorldState) []recipe.Choice {
	for _, reflex := range []bool{true, false} {
		for _, choice := range choices {
			if choice.Reflex == reflex && choice.When != nil && choice.When.Match(state.ROIReadings, state.LastAction) {
				return []recipe.Choice{choice}
			}
		}
	}
	var eligible []recipe.Choice
	for _, choice := range choices {
		if choice.When == nil {
			eligible = append(eligible, choice)
		}
	}
	return eligible
}
