package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/operator"
)

// pick is a decider that always chooses one id, recording what it saw.
type pick struct {
	id     string
	p      float64
	err    error
	calls  int
	states []string
	frames int
}

func (p *pick) Name() string { return "pick" }
func (p *pick) RankChoices(ctx context.Context, state, rules string, choices []nav.Choice) ([]decider.ScoredChoice, error) {
	return p.RankVisualChoices(ctx, state, rules, choices, nil)
}
func (p *pick) RankVisualChoices(_ context.Context, state, _ string, choices []nav.Choice, frame []byte) ([]decider.ScoredChoice, error) {
	p.calls++
	p.states = append(p.states, state)
	if len(frame) > 0 {
		p.frames++
	}
	if p.err != nil {
		return nil, p.err
	}
	var out []decider.ScoredChoice
	for _, c := range choices {
		s := decider.ScoredChoice{ChoiceID: c.ID}
		if c.ID == p.id {
			s.Probability = p.p
		} else {
			s.Probability = (1 - p.p) / float64(len(choices)-1)
		}
		out = append(out, s)
	}
	return decider.Normalize(out, choices)
}

// stage is an Actor whose screen changes after the named recovery ran.
type stage struct {
	fixes   string
	ran     []string
	screen  string
	actErr  error
	changed bool
}

func (s *stage) Act(_ context.Context, node string) error {
	s.ran = append(s.ran, node)
	if node == s.fixes {
		s.changed = true
	}
	return s.actErr
}

func (s *stage) Observe(context.Context) (Observation, error) {
	if s.changed {
		return Observation{Screen: "world", Frame: solid(color.Gray{200})}, nil
	}
	return Observation{Screen: s.screen, Frame: solid(color.Gray{40})}, nil
}

func blockerFor(a Actor) Blocker {
	return Blocker{Kind: "unknown_screen", Node: "RW.Blocked", Screen: "domain_entrance", Reason: "no F prompt", Frame: solid(color.Gray{40}), Actor: a,
		Recoveries: []Recovery{{Node: "Close", Description: "close any panel"}, {Node: "LeaveAny", Description: "leave the domain"}}}
}

func TestModelRunsTheChosenRecoveryAndResolvesOnAScreenChange(t *testing.T) {
	d := &pick{id: "Close", p: 0.9}
	a := &stage{fixes: "Close", screen: "domain_entrance"}
	m := Model{Decider: d, Settle: 1, Rules: "game rules"}
	outcome, detail, err := m.Resolve(context.Background(), blockerFor(a))
	if err != nil || outcome != Resolved || d.calls != 1 || d.frames != 1 || len(a.ran) != 1 || a.ran[0] != "Close" {
		t.Fatalf("outcome %v detail %q err %v calls %d frames %d ran %v", outcome, detail, err, d.calls, d.frames, a.ran)
	}
	if !strings.Contains(detail, `screen "domain_entrance" → "world"`) {
		t.Fatalf("detail %q", detail)
	}
	var state struct {
		Kind, Node, Screen string
		Round              int
	}
	if json.Unmarshal([]byte(d.states[0]), &state) != nil || state.Kind != "unknown_screen" || state.Node != "RW.Blocked" || state.Screen != "domain_entrance" || state.Round != 1 {
		t.Fatalf("state %s", d.states[0])
	}
}

func TestModelDeclinesWhatItCannotFix(t *testing.T) {
	// The model chooses none: nothing runs, the next resolver decides.
	d := &pick{id: none, p: 0.8}
	a := &stage{screen: "domain_entrance"}
	outcome, detail, err := Model{Decider: d, Settle: 1}.Resolve(context.Background(), blockerFor(a))
	if err != nil || outcome != NotMine || len(a.ran) != 0 || !strings.Contains(detail, "chose none") {
		t.Fatalf("none: %v %q %v ran %v", outcome, detail, err, a.ran)
	}
	// A low-confidence choice is none too.
	d = &pick{id: "Close", p: 0.4}
	if outcome, _, _ = (Model{Decider: d, Settle: 1}).Resolve(context.Background(), blockerFor(a)); outcome != NotMine || len(a.ran) != 0 {
		t.Fatalf("low confidence: %v ran %v", outcome, a.ran)
	}
	// Recoveries that change nothing: two rounds, then NotMine; the second
	// round's state lists what was tried.
	d = &pick{id: "LeaveAny", p: 0.9}
	outcome, detail, _ = (Model{Decider: d, Settle: 1}).Resolve(context.Background(), blockerFor(a))
	if outcome != NotMine || d.calls != 2 || len(a.ran) != 2 || !strings.Contains(d.states[1], `"tried":["LeaveAny"]`) || !strings.Contains(detail, "screen unchanged") {
		t.Fatalf("unchanged: %v %q calls %d ran %v states %v", outcome, detail, d.calls, a.ran, d.states)
	}
	// A decider error (the run's cap, the network) is declined, not failed.
	d = &pick{err: errors.New("run model cap reached: 20 calls")}
	outcome, detail, err = (Model{Decider: d, Settle: 1}).Resolve(context.Background(), blockerFor(&stage{}))
	if err != nil || outcome != NotMine || !strings.Contains(detail, "cap reached") {
		t.Fatalf("decider error: %v %q %v", outcome, detail, err)
	}
}

// A game not on its start screen is a screen in the way like any other: both
// model-backed resolvers take the blocker the start check raises.
func TestModelAndComputerTakeAStartScreenBlocker(t *testing.T) {
	d := &pick{id: "Close", p: 0.9}
	a := &stage{fixes: "Close", screen: "domain_entrance"}
	b := blockerFor(a)
	b.Kind = KindStartScreen
	if outcome, detail, err := (Model{Decider: d, Settle: 1}).Resolve(context.Background(), b); err != nil || outcome != Resolved || d.calls != 1 {
		t.Fatalf("model: %v %q %v calls %d", outcome, detail, err, d.calls)
	}
	desk := &desk{stage: stage{screen: "domain_entrance"}, fixesOn: "key ESC"}
	op := &script{actions: []operator.Action{{Kind: operator.Key, Key: "ESC"}, {Kind: operator.Done}, {Kind: operator.Done}}}
	on := blockerOn(desk)
	on.Kind = KindStartScreen
	if outcome, detail, err := (Computer{Operator: op, Settle: 1}).Resolve(context.Background(), on); err != nil || outcome != Resolved {
		t.Fatalf("computer: %v %q %v", outcome, detail, err)
	}
}

func TestModelDeclinesOtherKindsNestedBlockersAndRecipesWithoutRecoveries(t *testing.T) {
	d := &pick{id: "Close", p: 0.9}
	m := Model{Decider: d, Settle: 1}
	b := blockerFor(&stage{fixes: "Close"})
	b.Kind = "resource_delta"
	if outcome, _, _ := m.Resolve(context.Background(), b); outcome != NotMine || d.calls != 0 {
		t.Fatalf("other kind: %v calls %d", outcome, d.calls)
	}
	b = blockerFor(&stage{fixes: "Close"})
	b.Nested = true
	if outcome, _, _ := m.Resolve(context.Background(), b); outcome != NotMine || d.calls != 0 {
		t.Fatalf("nested: %v calls %d", outcome, d.calls)
	}
	b = blockerFor(&stage{fixes: "Close"})
	b.Recoveries = nil
	if outcome, _, _ := m.Resolve(context.Background(), b); outcome != NotMine || d.calls != 0 {
		t.Fatalf("no recoveries: %v calls %d", outcome, d.calls)
	}
	if outcome, _, _ := (Model{}).Resolve(context.Background(), blockerFor(&stage{})); outcome != NotMine {
		t.Fatalf("no decider: %v", outcome)
	}
}

func TestEncodeFrameBoundsTheWidth(t *testing.T) {
	png := EncodeFrame(solid(color.Gray{10}), 320)
	if len(png) < 24 || string(png[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("not a PNG: %d bytes", len(png))
	}
	w := int(png[16])<<24 | int(png[17])<<16 | int(png[18])<<8 | int(png[19])
	h := int(png[20])<<24 | int(png[21])<<16 | int(png[22])<<8 | int(png[23])
	if w != 320 || h != 180 {
		t.Fatalf("scaled to %dx%d", w, h)
	}
	if EncodeFrame(nil, 0) != nil {
		t.Fatal("nil frame")
	}
}
