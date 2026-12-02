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

// A skill reads a number with the time it was confirmed; a stale one, a
// field never read and a field of another type are not known.
func TestNumberIsAValueWithItsTime(t *testing.T) {
	r := newRun(t, `{
	  "readings": [
	    {"name": "hp", "node": "Hp", "kind": "text"},
	    {"name": "tdist", "node": "Dist", "kind": "text"},
	    {"name": "tname", "node": "Name", "kind": "text"}],
	  "fields": [
	    {"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"hold_ms": 2000}},
	    {"name": "target.distance", "type": "number", "from": "tdist", "estimate": {"hold_ms": 1500}},
	    {"name": "target.name", "type": "text", "from": "tname"}]}`)
	r.frame(time.Second, screen{"Hp": text("767/919"), "Dist": text("12m"), "Name": text("Kerubar")})
	read := r.at
	v, max, at, ok := r.s.Number("self.hp", r.at)
	if !ok || v != 767 || max != 919 || !at.Equal(read) {
		t.Fatalf("health %v/%v at %v known %v", v, max, at, ok)
	}
	if v, max, _, ok := r.s.Number("target.distance", r.at.Add(time.Second)); !ok || v != 12 || max != 0 {
		t.Fatalf("distance %v/%v known %v", v, max, ok)
	}
	if _, _, _, ok := r.s.Number("target.distance", r.at.Add(2*time.Second)); ok {
		t.Fatal("a distance past its hold is known")
	}
	if _, _, _, ok := r.s.Number("target.name", r.at); ok {
		t.Fatal("a text is a number")
	}
	if _, _, _, ok := r.s.Number("target.hp", r.at); ok {
		t.Fatal("an undeclared field is known")
	}
}
