package node

import (
	"errors"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

func TestRequireMoveAndMacroAreOneInputEach(t *testing.T) {
	readings := []Reading{{Name: "exit", Node: "Read.Exit", Kind: "text"}}
	when := cond.Condition{ROI: "exit", Contains: "退出"}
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

// A pin repeats on every row of a list; the row's name says which one.
func TestRequireClickOffsetReachesTheControlInTheLabelsRow(t *testing.T) {
	p := teleportGuard()
	p.ClickOffset = &MoveParams{DX: 600, DY: 15}
	p.Avoid = []string{"补充树脂"}
	page := text("秘境", 200, 120)
	o, err := ObserveAll(p.Readings, frame{"Read.Page": page, "Find.Teleport": text("传送", 480, 300)})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Authorize(o)
	if err != nil || in.Click == nil {
		t.Fatalf("authorize: %+v %v", in, err)
	}
	if x, y := in.Click.Center(); x != 1100 || y != 325 {
		t.Fatalf("center %d,%d, want 1100,325", x, y)
	}
	if err := in.CheckOnFrame(1600, 900); err != nil {
		t.Errorf("on the frame: %v", err)
	}
	if err := in.CheckOnFrame(1000, 900); !errors.Is(err, ErrUnknown) {
		t.Errorf("off the frame: %v", err)
	}

	// An avoided label under the moved point refuses the click.
	o.Observations["page"] = Observation{Hit: true, Boxes: []Box{{X: 1090, Y: 315, W: 60, H: 20, Text: "补充树脂"}}}
	if _, err := p.Authorize(o); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("avoided label under the moved click: %v", err)
	}

	for name, bad := range map[string]MoveParams{"zero": {}, "far": {DX: MaxMoveDelta + 1}} {
		p.ClickOffset = &bad
		if p.Validate() == nil {
			t.Errorf("%s offset accepted", name)
		}
	}
	key := 70
	p.Click, p.Key, p.ClickOffset = "", &key, &MoveParams{DX: 1}
	if p.Validate() == nil {
		t.Error("click_offset without a click accepted")
	}
}
