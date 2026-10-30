package node

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

func TestValidateMacroObservedSteps(t *testing.T) {
	key := 51
	// An until step budgets its whole until_ms; an aim step its aim_ms.
	total, err := ValidateMacro([]MacroStep{{Key: &key, Until: "Cur3"}, {WaitMS: 100}, {Aim: "Enemy", AimMS: 1000},
		{Key: &key, Until: "Cur3", UntilMS: 300, RetryMS: 100}})
	if err != nil || total != DefaultUntilMS+100+1000+300 {
		t.Fatalf("%d %v", total, err)
	}
	for name, steps := range map[string][]MacroStep{
		"until without key":  {{Until: "Cur3"}},
		"until with hold":    {{Key: &key, HoldMS: 100, Until: "Cur3"}},
		"until_ms alone":     {{Key: &key, UntilMS: 100}},
		"retry beyond until": {{Key: &key, Until: "Cur3", UntilMS: 100, RetryMS: 200}},
		"aim with key":       {{Key: &key, Aim: "Enemy"}},
		"aim with wait":      {{Aim: "Enemy", WaitMS: 5}},
		"aim gain too high":  {{Aim: "Enemy", Gain: 11}},
		"aim sweep too far":  {{Aim: "Enemy", AimSweep: MaxMoveDelta + 1}},
	} {
		if _, err := ValidateMacro(steps); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRequireWatchAndRepeat(t *testing.T) {
	readings := []Reading{{Name: "exit", Node: "Read.Exit", Kind: "text"}}
	when := cond.Condition{ROI: "exit", Contains: "退出"}
	key, space := 69, 32
	macro := []MacroStep{{Key: &key}}
	p := RequireParams{Readings: readings, When: when, Macro: macro,
		Watch: []WatchItem{{Node: "Dlg"}, {Node: "Flash", Key: &space, CooldownMS: 600, MinRise: 1500}}, Repeat: 3, RecordMS: 250}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	o := Observed{Values: map[string]string{"exit": "自动退出"}, Observations: map[string]Observation{
		"exit": {Hit: true, Boxes: []Box{{X: 1, Y: 1, W: 5, H: 5, Text: "自动退出"}}}}}
	in, err := p.Authorize(o)
	if err != nil || len(in.Watch) != 2 || in.Repeat != 3 || in.RecordMS != 250 || !in.MacroObserved() {
		t.Fatalf("%+v %v", in, err)
	}
	plain := RequireParams{Readings: readings, When: when, Macro: macro}
	if in, err := plain.Authorize(o); err != nil || in.MacroObserved() {
		t.Fatalf("a plain macro is blind: %+v %v", in, err)
	}
	observed := RequireParams{Readings: readings, When: when, Macro: []MacroStep{{Key: &key, Until: "Cur3"}}}
	if in, err := observed.Authorize(o); err != nil || !in.MacroObserved() {
		t.Fatalf("an until step is observed: %+v %v", in, err)
	}
	for name, p := range map[string]RequireParams{
		"watch without macro":  {Readings: readings, When: when, Key: &key, Watch: []WatchItem{{Node: "Dlg"}}},
		"repeat without macro": {Readings: readings, When: when, Key: &key, Repeat: 2},
		"repeat too many":      {Readings: readings, When: when, Macro: macro, Repeat: MaxMacroRepeat + 1},
		"blank watch node":     {Readings: readings, When: when, Macro: macro, Watch: []WatchItem{{Node: " "}}},
		"cooldown without key": {Readings: readings, When: when, Macro: macro, Watch: []WatchItem{{Node: "Dlg", CooldownMS: 100}}},
		"hold without key":     {Readings: readings, When: when, Macro: macro, Watch: []WatchItem{{Node: "Dlg", HoldMS: 100}}},
		"negative min_rise":    {Readings: readings, When: when, Macro: macro, Watch: []WatchItem{{Node: "Dlg", MinRise: -1}}},
		"record without macro": {Readings: readings, When: when, Key: &key, RecordMS: 250},
		"record too often":     {Readings: readings, When: when, Macro: macro, RecordMS: MinRecordMS - 1},
		"min_rise too large":   {Readings: readings, When: when, Macro: macro, Watch: []WatchItem{{Node: "Dlg", MinRise: MaxMinRise + 1}}},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s validated", name)
		} else if !strings.Contains(err.Error(), Require) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
