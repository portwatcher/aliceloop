package node

import (
	"testing"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

func TestRequireChordKeepsTheFreshGuard(t *testing.T) {
	p := RequireParams{Readings: []Reading{{Name: "quest", Node: "Quest", Kind: "text"}},
		When:  cond.Condition{ROI: "quest", Contains: "Talk"},
		Macro: []MacroStep{{Chord: []int{18, 49}, HoldMS: 80}}}
	if _, err := p.Authorize(Observed{Values: map[string]string{"quest": "Loading"}}); err == nil {
		t.Fatal("chord authorized without the current quest")
	}
	in, err := p.Authorize(Observed{Values: map[string]string{"quest": "Talk to NPC"}})
	if err != nil || len(in.Macro) != 1 || len(in.Macro[0].Chord) != 2 {
		t.Fatalf("authorized chord: %+v %v", in, err)
	}
	key := 70
	for _, step := range []MacroStep{
		{Chord: []int{18}}, {Chord: []int{18, 18}}, {Chord: []int{18, -1}},
		{Chord: []int{18, 49}, Key: &key}, {Chord: []int{18, 49}, WaitMS: 20},
		{Chord: []int{18, 49}, HoldMS: MaxChordMS + 1},
		{Chord: []int{18, 49}, Until: "Done"}, {Chord: []int{18, 49}, Aim: "Enemy"},
		{Chord: []int{1, 2, 3, 4, 5}},
	} {
		if _, err := ValidateMacro([]MacroStep{step}); err == nil {
			t.Errorf("invalid chord accepted: %+v", step)
		}
	}
	ms, err := ValidateMacro([]MacroStep{{Chord: []int{18, 49}}, {WaitMS: 100}})
	if err != nil || ms != MacroTapMS+100 {
		t.Fatalf("chord duration %d: %v", ms, err)
	}
}
