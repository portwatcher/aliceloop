package loop

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestConditionMatchesRequiresFreshInteractionBeforeStageOrGuard(t *testing.T) {
	c := recipe.Condition{ROI: "screen", Matches: `(?:^|\s)合成(?:\s|$)`}
	choices := []recipe.Choice{{ID: "interact", When: &c}, {ID: "wait", Fallback: true}}
	for _, text := range []string{"蒙德 合成台 UID", "", "F 合成 UID"} {
		e := &Engine{Recipe: &recipe.Recipe{Stages: []recipe.Stage{{ID: "approach", Until: &c}}}}
		state := blackboard.WorldState{ROIReadings: map[string]string{"screen": text}}
		want := text == "F 合成 UID"
		matched := eligibleChoices(choices, state)[0].ID == "interact"
		if matched != want {
			t.Fatalf("distant label triggered interaction: %q", text)
		}
		changed, err := e.verifyStage(state, state.ROIReadings, nil, false)
		if err != nil || changed != want || (e.stageIndex == 1) != want {
			t.Fatalf("distant label completed navigation: %q changed%v err%v", text, changed, err)
		}
		// Lazy conditions overwrite a previously positive reading with this
		// frame's negative/empty result before any match or short circuit.
		readings := map[string]string{"screen": "F 合成 UID"}
		calls := 0
		got, err := matchLiveCondition(c, readings, "", func(name string) (string, error) {
			calls++
			if name != "screen" {
				t.Fatal("unexpected ROI")
			}
			return text, nil
		})
		if err != nil || got != want || calls != 1 {
			t.Fatalf("regex used historical observation: %q got%v calls%d err%v", text, got, calls, err)
		}
	}
}
