package resolver

import (
	"context"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/operator"
)

// script is an operator that returns its actions in order, recording the
// turns it saw.
type script struct {
	actions []operator.Action
	err     error
	turns   []operator.Turn
}

func (*script) Name() string { return "script" }
func (s *script) Step(_ context.Context, t operator.Turn) (operator.Action, error) {
	s.turns = append(s.turns, t)
	if s.err != nil {
		return operator.Action{}, s.err
	}
	if len(s.turns) > len(s.actions) {
		return operator.Action{Kind: operator.GiveUp}, nil
	}
	return s.actions[len(s.turns)-1], nil
}

// desk is an Actor and Inputs whose screen changes once the named input
// arrived.
type desk struct {
	stage
	inputs     []string
	fixesOn    string
	inErr      error
	observeErr error
	empty      bool
}

func (d *desk) note(s string) error {
	d.inputs = append(d.inputs, s)
	if s == d.fixesOn {
		d.changed = true
	}
	return d.inErr
}
func (d *desk) Click(_ context.Context, x, y int, button string) error {
	return d.note(button + " click " + itoa(x) + "," + itoa(y))
}
func (d *desk) Key(_ context.Context, name string) error  { return d.note("key " + name) }
func (d *desk) Type(_ context.Context, text string) error { return d.note("type " + text) }
func (d *desk) Scroll(_ context.Context, x, y, n int) error {
	return d.note("scroll " + itoa(n))
}

// Observe returns frames of the screen's size, so the model keeps seeing
// a scaled frame and its coordinates keep being scaled back.
func (d *desk) Observe(context.Context) (Observation, error) {
	if d.observeErr != nil || d.empty {
		return Observation{}, d.observeErr
	}
	if d.changed {
		return Observation{Screen: "world", Frame: wide(color.Gray{200})}, nil
	}
	return Observation{Screen: d.screen, Frame: wide(color.Gray{40})}, nil
}

func itoa(i int) string { return strings.TrimSpace(strings.Repeat(" ", 0) + string(rune('0'+i%10))) }

// wide is a 2048×1152 frame, so the model sees a 1024-wide one and its
// coordinates are doubled.
func wide(c color.Color) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 2048, 1152))
	for y := 0; y < 1152; y += 8 {
		for x := 0; x < 2048; x += 8 {
			img.Set(x, y, c)
		}
	}
	return img
}

func blockerOn(d *desk) Blocker {
	tried := []string{"Close"}
	b := blockerFor(d)
	b.Frame = wide(color.Gray{40})
	b.Inputs, b.Tried = d, &tried
	return b
}

func TestComputerDrivesTheScreenAndResolvesOnDoneWithAChange(t *testing.T) {
	d := &desk{stage: stage{screen: "domain_entrance"}, fixesOn: "left click 4,6"}
	op := &script{actions: []operator.Action{{Kind: operator.Key, Key: "ESC"}, {Kind: operator.Click, X: 2, Y: 3, Reason: "the close button"}, {Kind: operator.Done}, {Kind: operator.Done}}}
	m := Computer{Operator: op, Settle: 1, Rules: "rules", MaxWidth: 1024}
	outcome, detail, err := m.Resolve(context.Background(), blockerOn(d))
	if err != nil || outcome != Resolved || len(op.turns) != 4 {
		t.Fatalf("outcome %v detail %q err %v turns %d", outcome, detail, err, len(op.turns))
	}
	if strings.Join(d.inputs, "|") != "key ESC|left click 4,6" {
		t.Fatalf("inputs %v", d.inputs)
	}
	first := op.turns[0]
	if first.Width != 1024 || first.Height != 576 || first.Rules != "rules" || !strings.Contains(first.State, `"recoveries_tried":["Close"]`) || len(first.History) != 0 {
		t.Fatalf("first turn %+v", first)
	}
	if h := op.turns[2].History; len(h) != 2 || h[0].Result != "screen unchanged" || !strings.Contains(h[1].Result, `"domain_entrance" → "world"`) {
		t.Fatalf("history %+v", h)
	}
	for _, want := range []string{"step 1: key ESC → screen unchanged", "step 2: click (2,3): the close button → screen", "step 3: done", `screen "domain_entrance" → "world"`} {
		if !strings.Contains(detail, want) {
			t.Fatalf("detail %q lacks %q", detail, want)
		}
	}
}

func TestComputerDeclinesWhatItCannotFix(t *testing.T) {
	cases := map[string]struct {
		op   *script
		d    *desk
		want string
	}{
		"give up":             {&script{actions: []operator.Action{{Kind: operator.GiveUp, Reason: "a login prompt"}}}, &desk{stage: stage{screen: "domain_entrance"}}, "give_up: a login prompt"},
		"done without change": {&script{actions: []operator.Action{{Kind: operator.Done}}}, &desk{stage: stage{screen: "domain_entrance"}}, "verify completion on the fresh full screen"},
		"operator error":      {&script{err: errors.New("capped")}, &desk{stage: stage{screen: "domain_entrance"}}, "step 1: capped"},
		"observation error":   {&script{}, &desk{observeErr: errors.New("capture failed")}, "initial observation unavailable"},
		"empty observation":   {&script{}, &desk{empty: true}, "initial observation unavailable"},
		"steps exhausted":     {&script{actions: []operator.Action{{Kind: operator.Wait}, {Kind: operator.Wait}, {Kind: operator.Wait}}}, &desk{stage: stage{screen: "domain_entrance"}}, "2 steps without done"},
		"input error":         {&script{actions: []operator.Action{{Kind: operator.Type, Text: "abc"}, {Kind: operator.GiveUp}}}, &desk{stage: stage{screen: "domain_entrance"}, inErr: errors.New("no text input")}, "type \"abc\" → no text input; screen unchanged"},
	}
	for name, c := range cases {
		m := Computer{Operator: c.op, Settle: 1, MaxSteps: 2}
		outcome, detail, err := m.Resolve(context.Background(), blockerOn(c.d))
		if err != nil || outcome != NotMine || !strings.Contains(detail, c.want) {
			t.Fatalf("%s: outcome %v detail %q err %v", name, outcome, detail, err)
		}
	}
	m := Computer{Operator: &script{}}
	d := &desk{stage: stage{screen: "domain_entrance"}}
	for name, b := range map[string]Blocker{
		"nested":     func() Blocker { b := blockerOn(d); b.Nested = true; return b }(),
		"other kind": func() Blocker { b := blockerOn(d); b.Kind = "resource_delta"; return b }(),
		"no inputs":  func() Blocker { b := blockerOn(d); b.Inputs = nil; return b }(),
	} {
		if outcome, _, err := m.Resolve(context.Background(), b); err != nil || outcome != NotMine {
			t.Fatalf("%s: %v %v", name, outcome, err)
		}
	}
	if outcome, _, _ := (Computer{}).Resolve(context.Background(), blockerOn(d)); outcome != NotMine {
		t.Fatal("no operator")
	}
}
