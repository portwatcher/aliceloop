package state

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// screen is a fake frame: what each node returns on it.
type screen map[string]node.Observation

func (s screen) Observe(name string) (node.Observation, error) {
	if o, ok := s[name]; ok {
		return o, nil
	}
	return node.Observation{}, nil
}

type counting struct {
	screen
	calls map[string]int
}

func (c *counting) Observe(name string) (node.Observation, error) {
	c.calls[name]++
	return c.screen.Observe(name)
}

func text(t string) node.Observation {
	return node.Observation{Hit: true, Boxes: []node.Box{{Text: t}}}
}

var hit = node.Observation{Hit: true}

func mustSpec(t *testing.T, js string) Spec {
	t.Helper()
	var s Spec
	dec := json.NewDecoder(strings.NewReader(js))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(nil); err != nil {
		t.Fatal(err)
	}
	return s
}

func cond(t *testing.T, js string) Cond {
	t.Helper()
	var c Cond
	if err := json.Unmarshal([]byte(js), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

type run struct {
	t   *testing.T
	s   *Store
	at  time.Time
	key uint64
}

func newRun(t *testing.T, spec string) *run {
	return &run{t: t, s: NewStore(mustSpec(t, spec)), at: time.Unix(1000, 0)}
}

// frame updates the state with one frame dt after the last.
func (r *run) frame(dt time.Duration, o node.Observer) Frame {
	r.at = r.at.Add(dt)
	r.key++
	return r.s.Update(r.at, r.key, o)
}

func (r *run) is(c string, want Tri) {
	r.t.Helper()
	if got := r.s.Eval(cond(r.t, c), r.at); got != want {
		r.t.Fatalf("%s at +%v: got %s, want %s (state %v)", c, r.at.Sub(time.Unix(1000, 0)), got, want, r.s.Values(r.at))
	}
}

func (r *run) value(field string) string {
	return r.s.Snapshot(r.at)[field].Value
}

const hudHP = `{
  "readings": [
    {"name": "hud", "node": "Hud", "kind": "presence"},
    {"name": "hp", "node": "Hp", "kind": "text", "valid_when": {"field": "ui.hud", "is": true}}
  ],
  "fields": [
    {"name": "ui.hud", "type": "bool", "from": "hud"},
    {"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"hold_ms": 1000}}
  ]}`

func TestUnknownUntilReadAndStaleAfterHold(t *testing.T) {
	r := newRun(t, hudHP)
	r.is(`{"field": "self.hp", "min": 1}`, Unknown)
	r.is(`{"field": "self.hp", "known": false}`, True)
	r.frame(200*time.Millisecond, screen{"Hud": hit, "Hp": text("767/919")})
	if got := r.value("self.hp"); got != "767/919" {
		t.Fatalf("hp %q", got)
	}
	r.is(`{"field": "self.hp", "min_ratio": 0.8, "max_ratio": 0.9}`, True)
	r.is(`{"field": "self.hp", "known": true}`, True)
	// the HUD goes: the HP is not read, and stays known for its hold only
	r.frame(500*time.Millisecond, screen{})
	r.is(`{"field": "ui.hud", "is": false}`, True)
	r.is(`{"field": "self.hp", "min": 700}`, True)
	r.frame(600*time.Millisecond, screen{})
	r.is(`{"field": "self.hp", "min": 700}`, Unknown)
	r.is(`{"not": {"field": "self.hp", "min": 700}}`, Unknown)
	r.is(`{"field": "self.hp", "known": false}`, True)
}

func TestPreconditionSkipsTheReading(t *testing.T) {
	r := newRun(t, hudHP)
	o := &counting{screen: screen{"Hp": text("10/10")}, calls: map[string]int{}}
	fr := r.frame(100*time.Millisecond, o)
	if o.calls["Hp"] != 0 || len(fr.Readings) != 1 {
		t.Fatalf("read HP without the HUD: %v %v", o.calls, fr.Readings)
	}
}

func TestEveryMSReusesTheLastReadingWithoutANewObservation(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "d", "node": "Dist", "kind": "text", "every_ms": 500}],
	  "fields": [{"name": "target.distance", "type": "number", "from": "d", "estimate": {"confirm": 2}}]}`)
	o := &counting{screen: screen{"Dist": text("12m")}, calls: map[string]int{}}
	r.frame(100*time.Millisecond, o)
	r.frame(100*time.Millisecond, o) // not due: the last reading stands, no second observation
	if o.calls["Dist"] != 1 || r.value("target.distance") != "" {
		t.Fatalf("calls %v, value %q", o.calls, r.value("target.distance"))
	}
	r.frame(500*time.Millisecond, o)
	if o.calls["Dist"] != 2 || r.value("target.distance") != "12" {
		t.Fatalf("calls %v, value %q", o.calls, r.value("target.distance"))
	}
}

func TestSameFrameUpdatesOnce(t *testing.T) {
	r := newRun(t, hudHP)
	o := &counting{screen: screen{"Hud": hit, "Hp": text("1/2")}, calls: map[string]int{}}
	r.frame(time.Millisecond, o)
	r.s.Update(r.at, r.key, o)
	if o.calls["Hud"] != 1 {
		t.Fatalf("calls %v", o.calls)
	}
}

func TestMedianAndRateRejectAMisread(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "d", "node": "Dist", "kind": "text"}],
	  "fields": [{"name": "target.distance", "type": "number", "from": "d", "pattern": "(\\d+)m",
	              "estimate": {"max_rate_per_s": 15}}]}`)
	r.frame(0, screen{"Dist": text("10m")})
	// "10m" read "0m" a frame later: 10 m in 0.2 s is too fast
	fr := r.frame(200*time.Millisecond, screen{"Dist": text("0m")})
	if r.value("target.distance") != "10" || fr.Rejected["target.distance"] == "" {
		t.Fatalf("value %q, rejected %v", r.value("target.distance"), fr.Rejected)
	}
	r.frame(200*time.Millisecond, screen{"Dist": text("9m")})
	if r.value("target.distance") != "9" {
		t.Fatalf("value %q", r.value("target.distance"))
	}
	// three in a row agree it moved: taken (a teleport, a new reading)
	for range 3 {
		r.frame(200*time.Millisecond, screen{"Dist": text("40m")})
	}
	if r.value("target.distance") != "40" {
		t.Fatalf("value %q", r.value("target.distance"))
	}
}

func TestMedianSmoothsSingleDigitLoss(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "d", "node": "Dist", "kind": "text"}],
	  "fields": [{"name": "d", "type": "number", "from": "d", "estimate": {"median": 3}}]}`)
	for _, s := range []string{"14m", "14m", "4m", "14m"} {
		r.frame(200*time.Millisecond, screen{"Dist": text(s)})
	}
	if r.value("d") != "14" {
		t.Fatalf("value %q", r.value("d"))
	}
}

func TestUnparsableReadingIsRecordedNotTaken(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "d", "node": "Dist", "kind": "text"}],
	  "fields": [{"name": "d", "type": "number", "from": "d", "pattern": "(\\d+)m"}]}`)
	fr := r.frame(0, screen{"Dist": text("me")})
	if r.value("d") != "" || !strings.Contains(fr.Rejected["d"], "no number") {
		t.Fatalf("value %q, rejected %v", r.value("d"), fr.Rejected)
	}
}

func TestConfirmIsHysteresis(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "x", "node": "X", "kind": "presence"}],
	  "fields": [{"name": "f", "type": "bool", "from": "x", "estimate": {"confirm": 2}}]}`)
	r.frame(0, screen{"X": hit})
	r.is(`{"field": "f", "known": true}`, False)
	r.frame(100*time.Millisecond, screen{"X": hit})
	r.is(`{"field": "f", "is": true}`, True)
	r.frame(100*time.Millisecond, screen{})
	r.is(`{"field": "f", "is": true}`, True)
	r.frame(100*time.Millisecond, screen{"X": hit})
	r.frame(100*time.Millisecond, screen{})
	r.frame(100*time.Millisecond, screen{})
	r.is(`{"field": "f", "is": false}`, True)
}

func TestInvalidateOnForgetsTheOldTargetsDistance(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "n", "node": "Name", "kind": "text"}, {"name": "d", "node": "Dist", "kind": "text", "every_ms": 1000}],
	  "fields": [
	    {"name": "target.name", "type": "text", "from": "n"},
	    {"name": "target.distance", "type": "number", "from": "d", "invalidate_on": ["target.name"], "estimate": {"hold_ms": 5000}}]}`)
	r.frame(0, screen{"Name": text("Drakan"), "Dist": text("12m")})
	r.is(`{"field": "target.distance", "max": 20}`, True)
	// Tab: a new target, its distance not read yet on this frame
	r.frame(200*time.Millisecond, screen{"Name": text("Supply Chest"), "Dist": text("12m")})
	r.is(`{"field": "target.distance", "max": 20}`, Unknown)
	r.is(`{"field": "target.name", "changed_within_ms": 500}`, True)
	r.frame(time.Second, screen{"Name": text("Supply Chest"), "Dist": text("3m")})
	r.is(`{"field": "target.distance", "max": 5}`, True)
}

func TestEnumCasesInOrder(t *testing.T) {
	spec := `{
	  "readings": [
	    {"name": "dead", "node": "Dead", "kind": "presence", "every_ms": 600},
	    {"name": "dlg", "node": "Dlg", "kind": "presence"},
	    {"name": "hud", "node": "Hud", "kind": "presence"}],
	  "fields": [{"name": "ui.screen", "type": "enum", "default": "unknown", "cases": [
	    {"value": "dead", "when": {"reading": "dead", "is": true}},
	    {"value": "dialogue", "when": {"reading": "dlg", "is": true}},
	    {"value": "world", "when": {"reading": "hud", "is": true}}]}]}`
	r := newRun(t, spec)
	r.frame(0, screen{"Hud": hit})
	r.is(`{"field": "ui.screen", "eq": "world"}`, True)
	// the death reading is not due: its last value stands in
	r.frame(200*time.Millisecond, screen{"Dlg": hit, "Dead": hit})
	r.is(`{"field": "ui.screen", "eq": "dialogue"}`, True)
	r.frame(500*time.Millisecond, screen{"Dead": hit})
	r.is(`{"field": "ui.screen", "eq": "dead"}`, True)
	r.frame(700*time.Millisecond, screen{})
	r.is(`{"field": "ui.screen", "in": ["unknown"]}`, True)
}

func TestEnumMapOverText(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "obj", "node": "Track", "kind": "text"}],
	  "fields": [{"name": "task.verb", "type": "enum", "from": "obj", "default": "unknown", "map": [
	    {"value": "talk", "match": "(?i)talk ?to"},
	    {"value": "defeat", "match": "(?i)(defeat|subdue|destroy)"},
	    {"value": "go", "match": "(?i)(go ?to|enter ?the|dive)"}]}]}`)
	r.frame(0, screen{"Track": text("Subdue Lake Guardian")})
	r.is(`{"field": "task.verb", "eq": "defeat"}`, True)
	r.frame(200*time.Millisecond, screen{"Track": text("Fly through the rings")})
	r.is(`{"field": "task.verb", "eq": "unknown"}`, True)
}

func TestGaugeFromPixelCountAndFalling(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "bar", "node": "HpBar", "kind": "presence"}],
	  "fields": [{"name": "self.hp", "type": "gauge", "from": "bar", "full": 280}]}`)
	for _, n := range []int{280, 280, 210} {
		r.frame(500*time.Millisecond, screen{"HpBar": {Hit: true, Count: n}})
	}
	if r.value("self.hp") != "75/100" {
		t.Fatalf("hp %q", r.value("self.hp"))
	}
	r.is(`{"field": "self.hp", "falling_ms": 3000}`, True)
	r.frame(4*time.Second, screen{"HpBar": {Hit: true, Count: 210}})
	r.is(`{"field": "self.hp", "falling_ms": 3000}`, False)
	r.is(`{"field": "self.hp", "stable_ms": 4000}`, True)
}

func TestReadingErrorGivesNoObservation(t *testing.T) {
	r := newRun(t, hudHP)
	fr := r.frame(0, failing{})
	if fr.Readings["hud"].Error == "" || r.value("ui.hud") != "" {
		t.Fatalf("%+v %q", fr.Readings, r.value("ui.hud"))
	}
}

type failing struct{}

func (failing) Observe(string) (node.Observation, error) {
	return node.Observation{}, errors.New("boom")
}

func TestThreeValuedCombination(t *testing.T) {
	r := newRun(t, hudHP)
	r.frame(0, screen{"Hud": hit})
	r.is(`{"all": [{"field": "ui.hud", "is": true}, {"field": "self.hp", "min": 1}]}`, Unknown)
	r.is(`{"all": [{"field": "ui.hud", "is": false}, {"field": "self.hp", "min": 1}]}`, False)
	r.is(`{"any": [{"field": "ui.hud", "is": true}, {"field": "self.hp", "min": 1}]}`, True)
	r.is(`{"any": [{"field": "ui.hud", "is": false}, {"field": "self.hp", "min": 1}]}`, Unknown)
}

func TestValidateRefusesBadDeclarations(t *testing.T) {
	for name, js := range map[string]string{
		"unknown from":          `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "b"}]}`,
		"number median on bool": `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "a", "estimate": {"median": 3}}]}`,
		"enum both":             `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "enum", "from": "a", "map": [{"value": "x", "match": "x"}], "cases": [{"value": "y", "when": {"reading": "a", "is": true}}]}]}`,
		"field in case":         `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "g", "type": "bool", "from": "a"}, {"name": "f", "type": "enum", "cases": [{"value": "y", "when": {"field": "g", "is": true}}]}]}`,
		"reading in valid":      `{"readings": [{"name": "a", "node": "A", "kind": "text", "valid_when": {"reading": "a", "is": true}}], "fields": [{"name": "f", "type": "bool", "from": "a"}]}`,
		"self invalidate":       `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "a", "invalidate_on": ["f"]}]}`,
		"gauge one group":       `{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "gauge", "from": "a", "pattern": "(\\d+)"}]}`,
	} {
		var s Spec
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(nil); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	s := mustSpec(t, hudHP)
	for _, js := range []string{`{"field": "nope", "is": true}`, `{"field": "self.hp", "is": true}`, `{"field": "ui.hud"}`, `{"reading": "hud", "is": true}`} {
		if err := cond(t, js).Validate(s); err == nil {
			t.Errorf("%s: accepted", js)
		}
	}
	if err := s.Validate(func(n string) bool { return n == "Hud" }); err == nil {
		t.Error("a reading of an undefined node was accepted")
	}
}

func TestStillScreenConfirmsWithoutReadingAgain(t *testing.T) {
	r := newRun(t, hudHP)
	o := &counting{screen: screen{"Hud": hit, "Hp": text("5/9")}, calls: map[string]int{}}
	r.s.Update(r.at, 7, o)
	r.at = r.at.Add(time.Second)
	r.s.Update(r.at, 7, o)
	r.at = r.at.Add(900 * time.Millisecond)
	r.is(`{"field": "self.hp", "known": true}`, True)
	if o.calls["Hud"] != 1 || o.calls["Hp"] != 1 {
		t.Fatalf("read again: %v", o.calls)
	}
}

func TestEarliestMapEntry(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "obj", "node": "Track", "kind": "text"}],
	  "fields": [{"name": "task.verb", "type": "enum", "from": "obj", "earliest": true, "map": [
	    {"value": "interact", "match": "(?i)investigate"}, {"value": "go", "match": "(?i)enter"}]}]}`)
	r.frame(0, screen{"Track": text("Enter Clione Lake Cave Investigate the cave")})
	r.is(`{"field": "task.verb", "eq": "go"}`, True)
}

func TestSummarizeCountsReadingsAndFields(t *testing.T) {
	rows := []Row{
		{T: 0, Facts: map[string]string{"ui.hud": "true"}, Readings: map[string]Raw{"hud": {Hit: true, Text: "767/767", MS: 4}, "bar": {Count: 300, MS: 1}}},
		{T: 0.2, Facts: map[string]string{"ui.hud": "false"}, Readings: map[string]Raw{"hud": {MS: 3}}, Rejected: map[string]string{"ui.hud": "x"}},
		{T: 0.4, Facts: map[string]string{}, Readings: map[string]Raw{"hud": {Error: "boom", MS: 3}}},
	}
	r := Summarize(rows)
	if r.Frames != 3 || len(r.Readings) != 2 || r.Readings[1].Name != "hud" || r.Readings[1].Hits != 1 || r.Readings[1].Errors != 1 {
		t.Fatalf("%+v", r)
	}
	if f := r.Fields[0]; f.Known != 2 || f.Changes != 2 || f.Rejected != 1 || f.Values["true"] != 1 {
		t.Fatalf("%+v", f)
	}
	var b strings.Builder
	if err := r.WriteMarkdown(&b); err != nil || !strings.Contains(b.String(), "767/767 ×1") {
		t.Fatalf("%v %s", err, b.String())
	}
}

const withEffects = `{
  "readings": [{"name": "auto", "node": "AutoMove", "kind": "presence"}, {"name": "d", "node": "Dist", "kind": "text"}],
  "fields": [
    {"name": "self.moving", "type": "bool", "from": "auto"},
    {"name": "task.distance", "type": "number", "from": "d"}],
  "effects": [{"node": "MQ.Go", "within_ms": 2000, "expect": {"field": "self.moving", "is": true}}],
  "progress": [{"field": "task.distance", "on": "decrease"}]}`

func TestAnActionWithoutEffectIsCounted(t *testing.T) {
	r := newRun(t, withEffects)
	r.frame(0, screen{"Dist": text("50m")})
	// before any action the agent's fields are known, and empty
	r.is(`{"not": {"all": [{"field": "agent.action", "eq": "MQ.Go"}, {"field": "agent.misses", "min": 3}]}}`, True)
	r.is(`{"field": "agent.action_ms", "known": false}`, True)
	r.s.RecordAction("MQ.Go", r.at)
	r.is(`{"field": "agent.effect", "eq": "pending"}`, True)
	r.frame(time.Second, screen{"Dist": text("50m")})
	r.frame(1500*time.Millisecond, screen{"Dist": text("50m")})
	r.is(`{"field": "agent.effect", "eq": "none"}`, True)
	r.is(`{"field": "agent.misses", "min": 1}`, True)
	r.s.RecordAction("MQ.Go", r.at)
	r.frame(2500*time.Millisecond, screen{"Dist": text("50m")})
	r.is(`{"all": [{"field": "agent.misses", "min": 2}, {"field": "agent.repeats", "min": 2}, {"field": "agent.action", "eq": "MQ.Go"}]}`, True)
	r.is(`{"field": "agent.stalled_ms", "min": 5000}`, True)
	// it works this time: the effect is met and the misses reset
	r.s.RecordAction("MQ.Go", r.at)
	r.frame(500*time.Millisecond, screen{"AutoMove": hit, "Dist": text("40m")})
	r.is(`{"all": [{"field": "agent.effect", "eq": "ok"}, {"field": "agent.misses", "max": 0}, {"field": "agent.stalled_ms", "max": 100}]}`, True)
}

func TestEffectsAndProgressValidate(t *testing.T) {
	for _, js := range []string{
		`{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "a"}], "effects": [{"node": "N", "within_ms": 10, "expect": {"field": "f", "is": true}}]}`,
		`{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "a"}], "effects": [{"node": "N", "within_ms": 1000, "expect": {"field": "g", "is": true}}]}`,
		`{"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "bool", "from": "a"}], "progress": [{"field": "f", "on": "decrease"}]}`,
	} {
		var s Spec
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(nil); err == nil {
			t.Errorf("accepted: %s", js)
		}
	}
	if err := cond(t, `{"field": "agent.misses", "min": 2}`).Validate(mustSpec(t, withEffects)); err != nil {
		t.Fatal(err)
	}
}

func TestTextPatternKeepsTheName(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "n", "node": "Name", "kind": "text"}],
	  "fields": [{"name": "target.name", "type": "text", "from": "n", "pattern": "([A-Za-z]{2}[A-Za-z' .-]*?)(?:\\s*[0-9Oo]+\\s*m)?\\s*$"}]}`)
	for in, want := range map[string]string{"5LakeGuardian 13m": "LakeGuardian", "Clione Lake Cave Entrance Om": "Clione Lake Cave Entrance", "Drakan Tracker": "Drakan Tracker"} {
		r.frame(time.Second, screen{"Name": text(in)})
		if got := r.value("target.name"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestOCRDigitsReadsOAsZero(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "d", "node": "Dist", "kind": "text"}],
	  "fields": [{"name": "d", "type": "number", "from": "d", "pattern": "([0-9OolI|]+)\\s*m", "ocr_digits": true}]}`)
	r.frame(0, screen{"Dist": text("the Om")})
	if r.value("d") != "0" {
		t.Fatalf("%q", r.value("d"))
	}
	r.frame(time.Second, screen{"Dist": text("1Om")})
	if r.value("d") != "10" {
		t.Fatalf("%q", r.value("d"))
	}
}

func TestKeepTakesTheFirstAndResistsOneMisread(t *testing.T) {
	r := newRun(t, `{
	  "readings": [{"name": "n", "node": "Name", "kind": "text"}],
	  "fields": [{"name": "target.boss", "type": "enum", "from": "n", "map": [{"value": "yes", "match": "Guardian"}, {"value": "no", "match": "[A-Za-z]{3}"}], "estimate": {"keep": 2}}]}`)
	r.frame(0, screen{"Name": text("5LakeGuardian 9m")})
	r.is(`{"field": "target.boss", "eq": "yes"}`, True)
	r.frame(300*time.Millisecond, screen{"Name": text("5Lake Guafdian 9m")})
	r.is(`{"field": "target.boss", "eq": "yes"}`, True)
	r.frame(300*time.Millisecond, screen{"Name": text("Supply Chest")})
	r.frame(300*time.Millisecond, screen{"Name": text("Supply Chest")})
	r.is(`{"field": "target.boss", "eq": "no"}`, True)
}

// OCR reads the HUD's thousands comma as a period as often as not: a gauge
// counts whole units, so "1.445/1,445" is 1445 of 1445, not 445.
func TestGaugeReadsAPeriodAsThousands(t *testing.T) {
	r := newRun(t, hudHP)
	for in, want := range map[string]string{"1.445/1,445": "1445/1445", "1.473/1.473 (+300)": "1473/1473", "767/919": "767/919", "1,324/1.445.": "1324/1445"} {
		r.frame(time.Second, screen{"Hud": hit, "Hp": text(in)})
		if got := r.value("self.hp"); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	if thousands("12.5") != "12.5" || thousands("1.2345") != "1.2345" {
		t.Error("a decimal point taken for a separator")
	}
}

// A quest tracker's step is its last line, under the quest's title: the
// latest match decides.
func TestLatestMapEntry(t *testing.T) {
	r := newRun(t, `{"readings": [{"name": "obj", "node": "Obj", "kind": "text"}],
	  "fields": [{"name": "task.verb", "type": "enum", "from": "obj", "latest": true, "map": [
	    {"value": "talk", "match": "(?i)talk ?to"}, {"value": "defeat", "match": "(?i)defeat"}, {"value": "interact", "match": "(?i)search|find"}]}]}`)
	for in, want := range map[string]string{
		"Search Daminu Forest with Robin Defeat the Kerubar attacking the members (0/3)": "defeat",
		"Find somebody to help Talk to Robin":                                            "talk",
		"Talk to Nania then search the camp":                                             "interact",
	} {
		r.frame(time.Second, screen{"Obj": text(in)})
		if got := r.value("task.verb"); got != want {
			t.Errorf("%q: %s, want %s", in, got, want)
		}
	}
	var s Spec
	if err := json.Unmarshal([]byte(`{"readings": [{"name": "o", "node": "O", "kind": "text"}], "fields": [{"name": "v", "type": "enum", "from": "o", "earliest": true, "latest": true, "map": [{"value": "a", "match": "a"}]}]}`), &s); err != nil || s.Validate(nil) == nil {
		t.Fatalf("earliest and latest together accepted: %v", err)
	}
}

// One capture judged for a second (a dispatch round where nothing
// matches) does not postpone the readings with every_ms: the next capture
// reads the ones due since the last real read.
func TestReplaysDoNotPostponeTheSchedule(t *testing.T) {
	r := newRun(t, `{"readings": [{"name": "track", "node": "Track", "kind": "text", "every_ms": 500}],
	  "fields": [{"name": "task.objective", "type": "text", "from": "track"}]}`)
	o := &counting{screen: screen{"Track": text("Talk to Nania")}, calls: map[string]int{}}
	r.s.Update(r.at, 1, o)
	for range 5 {
		r.at = r.at.Add(200 * time.Millisecond)
		r.s.Update(r.at, 1, o)
	}
	r.at = r.at.Add(100 * time.Millisecond)
	r.s.Update(r.at, 2, o)
	if o.calls["Track"] != 2 {
		t.Fatalf("the next capture read the tracker %d times in all, want 2", o.calls["Track"])
	}
}
