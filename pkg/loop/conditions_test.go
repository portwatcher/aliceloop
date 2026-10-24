package loop

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestConditionsUseCompleteOCRAndKeepRecipeOrder(t *testing.T) {
	choices := []recipe.Choice{
		{ID: "deploy", When: &recipe.Condition{ROI: "menu", Contains: "出战"}},
		{ID: "next", When: &recipe.Condition{ROI: "menu", Contains: "下一步"}},
		{ID: "wait", Fallback: true},
	}
	state := blackboard.WorldState{ROIReadings: map[string]string{"menu": strings.Repeat("菜单 ", 60) + "出战 下一步"}}
	got := eligibleChoices(choices, state)
	if len(got) != 1 || got[0].ID != "deploy" {
		t.Fatalf("late OCR label did not trigger: %+v", got)
	}
	if choices[0].When == nil {
		t.Fatal("mutated recipe condition")
	}
	state.ROIReadings["menu"] = "Loading"
	got = eligibleChoices(choices, state)
	if len(got) != 1 || got[0].ID != "wait" {
		t.Fatalf("unmatched guarded action was eligible: %+v", got)
	}
}

func TestReflexRequiresAllCurrentFrameGuards(t *testing.T) {
	choices := []recipe.Choice{
		{ID: "menu", When: &recipe.Condition{ROI: "menu", Contains: "Next"}},
		{ID: "parry", Reflex: true, When: &recipe.Condition{All: []recipe.Condition{
			{ROI: "combat", NotEmpty: true}, {ROI: "flash", NotEmpty: true},
		}}},
	}
	state := blackboard.WorldState{ROIReadings: map[string]string{"menu": "Next", "flash": "gold"}}
	if got := eligibleChoices(choices, state); got[0].ID != "menu" {
		t.Fatal("menu gold triggered a combat reflex")
	}
	state.ROIReadings["combat"] = "battle"
	if got := eligibleChoices(choices, state); got[0].ID != "parry" {
		t.Fatal("combat reflex did not preempt menu choice")
	}
}
