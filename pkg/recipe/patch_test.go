package recipe

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestPatchPreservesCalibratedWorkflowAndInputRecipe(t *testing.T) {
	base, err := Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(base)
	updated, err := ApplyPatch(base, []byte(`choices:
  - id: defensive_assist_parry
    description: This character dodges gold rather than switching
    reflex: true
    cooldown_ms: 650
    when: {roi: gold_flash, not_empty: true}
    steps: [{action: key_tap, key: RMB}]
`))
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(base)
	if string(before) != string(after) {
		t.Fatal("patch mutated the original recipe")
	}
	if updated.Target != base.Target || !reflect.DeepEqual(updated.Stages, base.Stages) || !reflect.DeepEqual(updated.Perception, base.Perception) || len(updated.Choices) != len(base.Choices) {
		t.Fatal("patch discarded calibrated behavior")
	}
	if updated.Choices[0].Stage != "battery" || updated.Choices[0].Steps[0].Key != "RMB" {
		t.Fatal("override lost its original stage or action")
	}
}

func TestPatchRejectsImplicitWorkflowChangesAndDanglingInputs(t *testing.T) {
	base, err := Load("../../examples/zzz_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, patch := range []string{
		`target: {driver: sim}`,
		`remove_choices: [does_not_exist]`,
		`remove_choices: [claim_daily_activity, claim_daily_activity]`,
		`choices: [{id: x, steps: [{action: wait, duration_ms: 1}]}, {id: x, steps: [{action: wait, duration_ms: 1}]}]`,
		`choices: [{id: x, when: {roi: unknown, not_empty: true}, steps: [{action: wait, duration_ms: 1}]}]`,
		"knowledge: {game_rules: test}\n---\nchoices: []",
	} {
		if _, err := ApplyPatch(base, []byte(patch)); err == nil {
			t.Fatalf("invalid patch accepted: %s", patch)
		}
	}
}
