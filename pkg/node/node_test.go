package node

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/cond"
	"github.com/portwatcher/aliceloop/pkg/nav"

	"github.com/portwatcher/aliceloop/pkg/decider"
)

// frame is one captured frame's recognition results by node name.
type frame map[string]Observation

func (f frame) Observe(node string) (Observation, error) {
	if obs, ok := f[node]; ok {
		return obs, nil
	}
	return Observation{}, nil
}

func text(s string, x, y int) Observation {
	return Observation{Hit: true, Boxes: []Box{{X: x, Y: y, W: 20 * len([]rune(s)), H: 20, Text: s}}}
}

func teleportGuard() RequireParams {
	return RequireParams{
		Readings: []Reading{{Name: "page", Node: "Read.Page", Kind: KindText}, {Name: "teleport", Node: "Find.Teleport", Kind: KindText}},
		When:     cond.Condition{All: []cond.Condition{{ROI: "page", Contains: "秘境"}, {ROI: "teleport", Contains: "传送"}}},
		Click:    "teleport",
		Avoid:    []string{"补充树脂"},
	}
}

func TestRequireAuthorizesOneTargetOnOneFrame(t *testing.T) {
	p := teleportGuard()
	o, err := ObserveAll(p.Readings, frame{"Read.Page": text("秘境 罪祸的终末", 200, 120), "Find.Teleport": text("传送", 480, 300)})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Authorize(o)
	if err != nil || in.Click == nil || in.Click.X != 480 {
		t.Fatalf("authorize: %+v %v", in, err)
	}
	if x, y := in.Click.Center(); x != 500 || y != 310 {
		t.Fatalf("center %d,%d", x, y)
	}
}

func TestRequireRefusesFalseUnknownAmbiguousAndAvoided(t *testing.T) {
	p := teleportGuard()
	cases := map[string]struct {
		f    frame
		want error
	}{
		"false":   {frame{"Read.Page": text("圣遗物推荐", 40, 20), "Find.Teleport": text("传送", 480, 300)}, ErrNotAuthorized},
		"missing": {frame{"Find.Teleport": text("传送", 480, 300)}, ErrUnknown},
		"two": {frame{"Read.Page": text("秘境", 200, 120), "Find.Teleport": {Hit: true, Boxes: []Box{
			{X: 480, Y: 300, W: 40, H: 20, Text: "传送"}, {X: 100, Y: 300, W: 40, H: 20, Text: "传送"}}}}, ErrUnknown},
		"avoided": {frame{"Read.Page": text("秘境", 200, 120), "Find.Teleport": {Hit: true, Boxes: []Box{{X: 480, Y: 300, W: 40, H: 20, Text: "传送 补充树脂"}}}}, ErrNotAuthorized},
	}
	for name, c := range cases {
		o, err := ObserveAll(p.Readings, c.f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Authorize(o); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
}

func TestRequireHoldsAKeyForABoundedTime(t *testing.T) {
	p := teleportGuard()
	p.Click = ""
	w, ms := 87, 1500
	p.Key, p.HoldMS = &w, &ms
	o, err := ObserveAll(p.Readings, frame{"Read.Page": text("秘境", 200, 120), "Find.Teleport": text("传送", 480, 300)})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Authorize(o)
	if err != nil || in.Key == nil || *in.Key != 87 || in.HoldMS == nil || *in.HoldMS != 1500 {
		t.Fatalf("authorize: %+v %v", in, err)
	}
	for _, bad := range []int{0, MaxHoldMS + 1} {
		v := bad
		p.HoldMS = &v
		if err := p.Validate(); err == nil {
			t.Errorf("hold_ms %d accepted", bad)
		}
	}
	p = teleportGuard()
	p.HoldMS = &ms
	if err := p.Validate(); err == nil {
		t.Fatal("hold_ms on a click accepted")
	}
}

func TestRequireRejectsNegativeOnlyGuards(t *testing.T) {
	p := teleportGuard()
	p.When = cond.Condition{ROI: "page", NotContains: "补充树脂"}
	if err := p.Validate(); err == nil {
		t.Fatal("a negative-only guard authorized input")
	}
	p = teleportGuard()
	p.Key = new(int)
	if err := p.Validate(); err == nil {
		t.Fatal("click and key together were accepted")
	}
}

func TestCompareIsStrictAndUnknownMisses(t *testing.T) {
	p := CompareParams{Left: Reading{Name: "resin", Node: "Read.Resin", Kind: KindNumber}, Op: "gte", Value: "40"}
	for value, want := range map[string]bool{"40": true, "160": true, "39": false} {
		hit, err := p.Hit(Observed{Values: map[string]string{"resin": value}})
		if err != nil || hit != want {
			t.Errorf("%s: hit=%v err=%v", value, hit, err)
		}
	}
	for _, bad := range []string{"", "160/200", "1,000", "40 树脂"} {
		if hit, err := p.Hit(Observed{Values: map[string]string{"resin": bad}}); hit || err == nil {
			t.Errorf("%q: hit=%v err=%v", bad, hit, err)
		}
	}
	p.Op = "ne"
	if hit, _ := p.Hit(Observed{Values: map[string]string{"resin": ""}}); hit {
		t.Fatal("unknown satisfied ne")
	}
	if err := (CompareParams{Left: p.Left, Op: "gte", Value: "4e1"}).Validate(); err == nil {
		t.Fatal("non-decimal constant accepted")
	}
}

func TestSnapshotVerifyIsExactAndConsumesTheBaseline(t *testing.T) {
	var s Store
	snap := SnapshotParams{ID: "before", Readings: []Reading{{Name: "resin", Node: "Read.Resin", Kind: KindNumber}, {Name: "cost", Node: "Read.Cost", Kind: KindNumber}}}
	if _, err := s.Capture(snap, Observed{Values: map[string]string{"resin": "160", "cost": "40"}}); err != nil {
		t.Fatal(err)
	}
	sign := -1
	check := VerifyDeltaParams{Readings: []Reading{{Name: "resin", Node: "Read.Resin", Kind: KindNumber}},
		Checks: []cond.NumericDelta{{Snapshot: "before", ROI: "resin", Equals: cond.NumericChange{AmountROI: "cost", Sign: sign}}}}
	if _, err := s.Verify(check, Observed{Values: map[string]string{"resin": "121"}}); !errors.Is(err, ErrNumericEvidence) {
		t.Fatalf("mismatch accepted: %v", err)
	}
	ev, err := s.Verify(check, Observed{Values: map[string]string{"resin": "120"}})
	if err != nil || len(ev) != 1 || ev[0].Actual != "-40" {
		t.Fatalf("verify: %+v %v", ev, err)
	}
	if _, err := s.Verify(check, Observed{Values: map[string]string{"resin": "120"}}); err == nil {
		t.Fatal("a consumed baseline verified twice")
	}
	if _, err := s.Capture(snap, Observed{Values: map[string]string{"resin": "12O", "cost": "40"}}); err == nil {
		t.Fatal("malformed number captured")
	}
}

func menuCatalog() Catalog {
	return Catalog{Screens: []ScreenDef{{Name: "main", Signature: "Sig.Main"}, {Name: "source", Signature: "Sig.Source"}, {Name: "purchase", Signature: "Sig.Purchase"}}}
}

func TestScreenUnknownIsARealStateAndAmbiguityFailsClosed(t *testing.T) {
	c := menuCatalog()
	hit, got, err := ScreenParams{Expect: []string{"source"}}.Hit(c, frame{"Sig.Source": {Hit: true}})
	if err != nil || !hit || got.Screen != "source" {
		t.Fatalf("source: %v %+v %v", hit, got, err)
	}
	hit, got, _ = ScreenParams{Expect: []string{ScreenUnknown}}.Hit(c, frame{})
	if !hit || got.Screen != ScreenUnknown {
		t.Fatalf("unknown: %v %+v", hit, got)
	}
	hit, got, _ = ScreenParams{Expect: []string{"source", "purchase"}}.Hit(c, frame{"Sig.Source": {Hit: true}, "Sig.Purchase": {Hit: true}})
	if hit || got.Screen != ScreenAmbiguous {
		t.Fatalf("ambiguous: %v %+v", hit, got)
	}
	if err := (ScreenParams{Expect: []string{"inventory"}}).Validate(c); err == nil {
		t.Fatal("undeclared screen accepted")
	}
}

type countingDecider struct{ calls int }

func (d *countingDecider) Name() string { return "counting" }
func (d *countingDecider) RankChoices(_ context.Context, state, _ string, choices []nav.Choice) ([]decider.ScoredChoice, error) {
	d.calls++
	if !strings.Contains(state, "eligible") {
		return nil, errors.New("state lacks eligibility")
	}
	return []decider.ScoredChoice{{ChoiceID: choices[len(choices)-1].ID, Probability: 1}}, nil
}

func TestDecideCallsTheDeciderOnlyForTwoOrMoreEligible(t *testing.T) {
	p := DecideParams{Candidates: []Candidate{{Node: "A", Description: "a"}, {Node: "B", Description: "b"}, {Node: "C", Description: "c"}}}
	d := &countingDecider{}
	got, err := p.Choose(context.Background(), frame{"B": {Hit: true}}, d, nil, nil)
	if err != nil || got.Chosen != "B" || got.Ranked || d.calls != 0 {
		t.Fatalf("single: %+v %v calls=%d", got, err, d.calls)
	}
	got, err = p.Choose(context.Background(), frame{}, d, nil, nil)
	if err != nil || got.Chosen != "" || d.calls != 0 {
		t.Fatalf("none: %+v %v", got, err)
	}
	got, err = p.Choose(context.Background(), frame{"A": {Hit: true}, "C": {Hit: true}}, d, nil, nil)
	if err != nil || got.Chosen != "C" || !got.Ranked || d.calls != 1 {
		t.Fatalf("ranked: %+v %v calls=%d", got, err, d.calls)
	}
	if _, err := p.Choose(context.Background(), frame{"A": {Hit: true}, "C": {Hit: true}}, nil, nil, nil); err == nil {
		t.Fatal("two eligible candidates without a decider were resolved silently")
	}
}

// visualDecider takes frames and records them.
type visualDecider struct {
	countingDecider
	frames [][]byte
}

func (d *visualDecider) RankVisualChoices(ctx context.Context, state, rules string, choices []nav.Choice, frame []byte) ([]decider.ScoredChoice, error) {
	d.frames = append(d.frames, frame)
	return d.RankChoices(ctx, state, rules, choices)
}

// A decider that takes frames gets the decision's frame with the question,
// and the frame is only encoded when a question goes out.
func TestDecideSendsTheFrameWithItsQuestion(t *testing.T) {
	p := DecideParams{Candidates: []Candidate{{Node: "A", Description: "a"}, {Node: "B", Description: "b"}}}
	encoded := 0
	shot := func() []byte {
		encoded++
		return []byte("png")
	}
	d := &visualDecider{}
	if _, err := p.Choose(context.Background(), frame{"A": {Hit: true}}, d, nil, shot); err != nil || encoded != 0 || len(d.frames) != 0 {
		t.Fatalf("one eligible: err %v, encoded %d, frames %d", err, encoded, len(d.frames))
	}
	two := frame{"A": {Hit: true}, "B": {Hit: true}}
	got, err := p.Choose(context.Background(), two, d, nil, shot)
	if err != nil || got.Chosen != "B" || encoded != 1 || len(d.frames) != 1 || string(d.frames[0]) != "png" {
		t.Fatalf("two eligible: %+v %v, encoded %d, frames %q", got, err, encoded, d.frames)
	}
	// A decider without eyes gets the same question, and nothing is encoded.
	encoded = 0
	if _, err := p.Choose(context.Background(), two, &countingDecider{}, nil, shot); err != nil || encoded != 0 {
		t.Fatalf("a text decider: %v, encoded %d", err, encoded)
	}
}

// A label on the frame does not make a candidate the way to go: an
// alternative is chosen against another candidate, never by elimination.
func TestDecideNeverTakesALoneAlternative(t *testing.T) {
	p := DecideParams{Candidates: []Candidate{{Node: "Wanted", Description: "the way"}, {Node: "Bag", Description: "a side door", Alternative: true}}}
	d := &countingDecider{}
	got, err := p.Choose(context.Background(), frame{"Bag": {Hit: true}}, d, nil, nil)
	if err != nil || got.Chosen != "" || got.Declined == "" || d.calls != 0 || len(got.Eligible) != 1 {
		t.Fatalf("alone: %+v %v calls=%d", got, err, d.calls)
	}
	got, err = p.Choose(context.Background(), frame{"Wanted": {Hit: true}}, d, nil, nil)
	if err != nil || got.Chosen != "Wanted" || got.Declined != "" || d.calls != 0 {
		t.Fatalf("the unmarked candidate alone: %+v %v", got, err)
	}
	got, err = p.Choose(context.Background(), frame{"Wanted": {Hit: true}, "Bag": {Hit: true}}, d, nil, nil)
	if err != nil || got.Chosen != "Bag" || !got.Ranked || d.calls != 1 {
		t.Fatalf("against another: the decider may still pick it: %+v %v", got, err)
	}
}

func TestReadingOrderJoinsRowsTopToBottom(t *testing.T) {
	o := Observation{Hit: true, Boxes: []Box{{X: 300, Y: 122, H: 20, Text: "罪祸的终末"}, {X: 480, Y: 300, H: 20, Text: "传送"}, {X: 200, Y: 120, H: 20, Text: "秘境"}}}
	if got := o.Value(KindText); got != "秘境 罪祸的终末 传送" {
		t.Fatalf("value %q", got)
	}
	if (Observation{}).Value(KindPresence) != "" || (Observation{Hit: true}).Value(KindPresence) != "present" {
		t.Fatal("presence")
	}
}
