package bridge

import "testing"

func TestMacroDurationBoundsTheSequence(t *testing.T) {
	if ms, err := MacroDuration([]MacroStep{{Chord: []string{"ALT", "1"}, HoldMS: 80}}); err != nil || ms != 80 {
		t.Fatalf("chord duration %d: %v", ms, err)
	}
	total, err := MacroDuration([]MacroStep{{Key: "E"}, {WaitMS: 700}, {Key: "LMB", HoldMS: 2000}})
	if err != nil || total != MacroTapMS+700+2000 {
		t.Fatalf("%d %v", total, err)
	}
	for name, steps := range map[string][]MacroStep{
		"one chord key":       {{Chord: []string{"ALT"}}},
		"duplicate chord key": {{Chord: []string{"ALT", "alt"}}},
		"blank chord key":     {{Chord: []string{"ALT", ""}}},
		"chord and key":       {{Chord: []string{"ALT", "1"}, Key: "F"}},
		"long chord":          {{Chord: []string{"ALT", "1"}, HoldMS: MaxChordMS + 1}},
		"empty":               nil,
		"key with wait":       {{Key: "E", WaitMS: 5}},
		"negative hold":       {{Key: "E", HoldMS: -1}},
		"blank step":          {{}},
		"too long":            {{WaitMS: 8000}, {WaitMS: 8000}, {WaitMS: 8000}},
	} {
		if _, err := MacroDuration(steps); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	long := make([]MacroStep, MaxMacroKeys+1)
	for i := range long {
		long[i] = MacroStep{Key: "E"}
	}
	if _, err := MacroDuration(long); err == nil {
		t.Error("too many steps accepted")
	}
}
