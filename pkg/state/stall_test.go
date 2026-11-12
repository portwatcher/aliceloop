package state

import (
	"encoding/json"
	"testing"
	"time"
)

// The tracker's objective as OCR read it on video 2 at 5 fps: the same
// line varies a few letters and picks up the icon as noise, and only a new
// step is another text.
func TestTextProgressIsOCRTolerant(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		moved bool
	}{
		{"Dive and move deeper nto the Cave", "..！. Dive and move deepe: nto the Cave", false},
		{"Dive into the water", "fi...i..... + ... t. Dive into the water", false},
		{"'.·.!.....·.. 1911 Enter Clione Lake Cave Itvesugateer", `！ ".·—!!" · 0n EnterClone Lake Cave Investigate tite cave`, false},
		{"Dive into the water", "！ ·..·.*.-！.··. Dive and move deeper into the Cave", true},
		{"Enter Clione Lake Cave Investigate the cave", "Dive into the water", true},
		{"Talk to Mia", "Defeat the Drakan", true},
	} {
		if got := textMoved(c.a, c.b); got != c.moved {
			t.Errorf("textMoved(%q, %q) = %v, want %v", c.a, c.b, got, c.moved)
		}
	}
}

const stalling = `{
  "readings": [
    {"name": "track", "node": "Track", "kind": "text"},
    {"name": "d", "node": "Dist", "kind": "text"},
    {"name": "dead", "node": "Dead", "kind": "presence"}],
  "fields": [
    {"name": "task.objective", "type": "text", "from": "track", "estimate": {"hold_ms": 60000}},
    {"name": "task.count", "type": "gauge", "from": "track", "pattern": "\\((\\d+)/(\\d+)\\)", "estimate": {"hold_ms": 60000}},
    {"name": "task.distance", "type": "number", "from": "d", "estimate": {"hold_ms": 60000}},
    {"name": "self.dead", "type": "bool", "from": "dead"}],
  "effects": [{"node": "Boss", "within_ms": 1000, "expect": {"field": "self.dead", "is": false}}],
  "progress": [
    {"field": "task.objective", "on": "change"},
    {"field": "task.distance", "on": "decrease"},
    {"field": "task.count", "on": "increase"},
    {"node": "Boss"}],
  "stall": {"after_ms": 10000, "unless": {"field": "self.dead", "is": true}}}`

func track(objective string) screen { return screen{"Track": text(objective)} }

func TestOCRNoiseIsNoProgressAndTheTaskStalls(t *testing.T) {
	r := newRun(t, stalling)
	r.frame(0, track("Dive into the water"))
	r.is(`{"field": "agent.stalled", "is": false}`, True)
	for _, noisy := range []string{"fi.. Dive into the water", "Diveintothe water", "Dive nto the water", "..! Dive into the waler"} {
		r.frame(3*time.Second, track(noisy))
	}
	r.is(`{"field": "agent.stalled_ms", "min": 12000}`, True)
	r.is(`{"field": "agent.stalled", "is": true}`, True)
	// another step is progress
	r.frame(time.Second, track("Dive and move deeper into the Cave"))
	r.is(`{"all": [{"field": "agent.stalled", "is": false}, {"field": "agent.stalled_ms", "max": 0}]}`, True)
}

func TestACountThatRisesIsProgress(t *testing.T) {
	r := newRun(t, stalling)
	r.frame(0, track("Defeat the group of Drakan (3/11)"))
	r.frame(9*time.Second, track("Defeat the group of Drakan (3/11)"))
	r.frame(900*time.Millisecond, track("Defeat the group of Drakan (4/11)"))
	r.frame(9*time.Second, track("Defeat the group of Drakan (4/11)"))
	r.is(`{"field": "agent.stalled", "is": false}`, True)
	r.frame(2*time.Second, track("Defeat the group of Drakan (4/11)"))
	r.is(`{"field": "agent.stalled", "is": true}`, True)
}

func TestTheLadderClimbsUntilProgress(t *testing.T) {
	r := newRun(t, stalling)
	r.frame(0, screen{"Track": text("Go to the cave"), "Dist": text("50m")})
	r.frame(11*time.Second, screen{"Track": text("Go to the cave"), "Dist": text("50m")})
	r.is(`{"field": "agent.stalled", "is": true}`, True)
	// a rung ran: a new period, one level up, the rung remembered
	if lv := r.s.StallRung(r.at, "model"); lv != 1 {
		t.Fatalf("level %d", lv)
	}
	r.is(`{"all": [{"field": "agent.stalled", "is": false}, {"field": "agent.stall_level", "min": 1}]}`, True)
	r.frame(11*time.Second, screen{"Track": text("Go to the cave"), "Dist": text("50m")})
	r.is(`{"field": "agent.stalled", "is": true}`, True)
	r.s.StallRung(r.at, "pause")
	if got := r.s.StallRungs(); len(got) != 2 || got[0] != "model" {
		t.Fatalf("rungs %v", got)
	}
	// the distance falls: progress, the ladder starts over
	r.frame(time.Second, screen{"Track": text("Go to the cave"), "Dist": text("40m")})
	r.is(`{"field": "agent.stall_level", "max": 0}`, True)
	if got := r.s.StallRungs(); len(got) != 0 {
		t.Fatalf("rungs after progress %v", got)
	}
}

func TestAnExcusedFrameHoldsTheStallClock(t *testing.T) {
	r := newRun(t, stalling)
	r.frame(0, track("Go to the cave"))
	r.frame(8*time.Second, screen{"Track": text("Go to the cave"), "Dead": hit})
	r.frame(8*time.Second, screen{"Track": text("Go to the cave"), "Dead": hit})
	r.frame(5*time.Second, track("Go to the cave"))
	r.is(`{"all": [{"field": "agent.stalled", "is": false}, {"field": "agent.stalled_ms", "min": 20000}]}`, True)
	r.frame(6*time.Second, track("Go to the cave"))
	r.is(`{"field": "agent.stalled", "is": true}`, True)
}

func TestANodesEffectIsProgress(t *testing.T) {
	r := newRun(t, stalling)
	r.frame(0, track("Defeat the boss"))
	r.frame(9*time.Second, track("Defeat the boss"))
	r.s.RecordAction("Boss", r.at)
	r.frame(500*time.Millisecond, track("Defeat the boss"))
	r.frame(9*time.Second, track("Defeat the boss"))
	r.is(`{"field": "agent.stalled", "is": false}`, True)
}

func TestNoProgressNoStall(t *testing.T) {
	r := newRun(t, withoutProgress)
	r.frame(0, track("Go"))
	r.frame(time.Hour, track("Go"))
	r.is(`{"field": "agent.stalled", "is": false}`, True)
	if r.s.Spec().StallAfter() != 0 {
		t.Fatal("a state without progress has a stall period")
	}
	if got := mustSpec(t, withEffects).StallAfter(); got != DefaultStallMS*time.Millisecond {
		t.Fatalf("default %v", got)
	}
}

const withoutProgress = `{"readings": [{"name": "track", "node": "Track", "kind": "text"}],
  "fields": [{"name": "task.objective", "type": "text", "from": "track"}]}`

func TestStallValidates(t *testing.T) {
	base := `"readings": [{"name": "a", "node": "A", "kind": "text"}], "fields": [{"name": "f", "type": "number", "from": "a"}]`
	for _, tail := range []string{
		`"stall": {"after_ms": 60000}`,
		`"progress": [{"field": "f", "on": "decrease"}], "stall": {"after_ms": 500}`,
		`"progress": [{"field": "f", "on": "decrease"}], "stall": {"unless": {"field": "agent.stalled", "is": true}}`,
		`"progress": [{"field": "f", "on": "decrease"}], "stall": {"unless": {"field": "g", "is": true}}`,
		`"progress": [{"node": "N"}]`,
		`"effects": [{"node": "N", "within_ms": 1000, "expect": {"field": "f", "min": 1}}], "progress": [{"node": "N", "field": "f", "on": "decrease"}]`,
	} {
		var s Spec
		js := "{" + base + ", " + tail + "}"
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(nil); err == nil {
			t.Errorf("accepted: %s", js)
		}
	}
}
