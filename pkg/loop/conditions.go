package loop

import (
	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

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
