package node

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestRequireMoveAndMacroAreOneInputEach(t *testing.T) {
	readings := []Reading{{Name: "exit", Node: "Read.Exit", Kind: "text"}}
	when := recipe.Condition{ROI: "exit", Contains: "退出"}
	o := Observed{Values: map[string]string{"exit": "自动退出"}, Observations: map[string]Observation{
		"exit": {Hit: true, Boxes: []Box{{X: 1, Y: 1, W: 5, H: 5, Text: "自动退出"}}}}}
	key := 69
	move := RequireParams{Readings: readings, When: when, Move: &MoveParams{DX: 60}}
	in, err := move.Authorize(o)
	if err != nil || in.Move == nil || in.Move.DX != 60 || in.Key != nil || in.Click != nil {
		t.Fatalf("move: %+v %v", in, err)
	}
	macro := RequireParams{Readings: readings, When: when, Macro: []MacroStep{{Key: &key}, {WaitMS: 700}, {Key: &key, HoldMS: 1000}}}
	in, err = macro.Authorize(o)
	if err != nil || len(in.Macro) != 3 || in.Key != nil {
		t.Fatalf("macro: %+v %v", in, err)
	}
	if total, err := ValidateMacro(macro.Macro); err != nil || total != 40+700+1000 {
		t.Fatalf("macro duration %d %v", total, err)
	}
	for name, p := range map[string]RequireParams{
		"move and key":                 {Readings: readings, When: when, Key: &key, Move: &MoveParams{DX: 1}},
		"macro and click":              {Readings: readings, When: when, Click: "exit", Macro: []MacroStep{{Key: &key}}},
		"zero move":                    {Readings: readings, When: when, Move: &MoveParams{}},
		"move too far":                 {Readings: readings, When: when, Move: &MoveParams{DX: MaxMoveDelta + 1}},
		"macro step with key and wait": {Readings: readings, When: when, Macro: []MacroStep{{Key: &key, WaitMS: 10}}},
		"macro too long":               {Readings: readings, When: when, Macro: []MacroStep{{WaitMS: 8000}, {WaitMS: 8000}, {WaitMS: 8000}}},
		"empty macro step":             {Readings: readings, When: when, Macro: []MacroStep{{}}},
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s validated", name)
		} else if !strings.Contains(err.Error(), Require) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A false guard sends nothing, whatever the input kind.
	if _, err := move.Authorize(Observed{Values: map[string]string{"exit": ""}, Observations: map[string]Observation{"exit": {}}}); err == nil {
		t.Fatal("move authorized on a false guard")
	}
}
