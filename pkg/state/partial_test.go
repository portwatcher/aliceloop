package state

import (
	"testing"
	"time"
)

// A fight's checks update only the fields they judge, and what those
// depend on: the distance, the target's presence that invalidates it, the
// HUD its reading waits for; the tracker is not read.
func TestUpdateForReadsOnlyWhatTheFieldsNeed(t *testing.T) {
	r := newRun(t, `{
	  "readings": [
	    {"name": "hud", "node": "Hud", "kind": "presence"},
	    {"name": "tbar", "node": "Bar", "kind": "presence", "valid_when": {"field": "ui.hud", "is": true}},
	    {"name": "tdist", "node": "Dist", "kind": "text", "valid_when": {"field": "ui.hud", "is": true}},
	    {"name": "track", "node": "Track", "kind": "text", "valid_when": {"field": "ui.hud", "is": true}}],
	  "fields": [
	    {"name": "ui.hud", "type": "bool", "from": "hud"},
	    {"name": "target.present", "type": "bool", "from": "tbar"},
	    {"name": "target.distance", "type": "number", "from": "tdist", "invalidate_on": ["target.present"]},
	    {"name": "task.objective", "type": "text", "from": "track"}]}`)
	frame := screen{"Hud": hit, "Bar": hit, "Dist": text("12m"), "Track": text("Defeat the Kerubar")}
	c := &counting{screen: frame, calls: map[string]int{}}
	r.at = r.at.Add(time.Second)
	r.key++
	r.s.UpdateFor(r.at, r.key, c, []string{"target.distance"})
	if c.calls["Track"] != 0 || c.calls["Dist"] != 1 || c.calls["Bar"] != 1 || c.calls["Hud"] != 1 {
		t.Fatalf("read %v", c.calls)
	}
	if got := r.value("target.distance"); got != "12" {
		t.Fatalf("distance %q", got)
	}
	if got := r.value("task.objective"); got != "" {
		t.Fatalf("the objective was updated: %q", got)
	}
	r.frame(time.Second, frame)
	if got := r.value("task.objective"); got != "Defeat the Kerubar" {
		t.Fatalf("a whole update after: %q", got)
	}
}
