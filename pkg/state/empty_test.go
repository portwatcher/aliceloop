package state

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
)

const placeSpec = `{
  "readings": [
    {"name": "place", "node": "Place", "kind": "text"},
    {"name": "prompt", "node": "Prompt", "kind": "text"}
  ],
  "fields": [
    {"name": "place.name", "type": "text", "from": "place", "estimate": {"hold_ms": 1000}},
    {"name": "place.kind", "type": "enum", "from": "place", "default": "world",
     "map": [{"value": "dungeon", "match": "(?i)cave"}], "estimate": {"hold_ms": 1000}},
    {"name": "ui.prompt_kind", "type": "enum", "from": "prompt", "default": "other", "empty": "none",
     "map": [{"value": "talk", "match": "^F ?Talk"}]}
  ]}`

// A place name read empty is not a name that matches no dungeon: the
// dungeon holds for its hold, then is unknown; only a name read and not a
// dungeon's makes it the world (docs/state-review.md §5).
func TestEmptyReadingIsNoObservation(t *testing.T) {
	for name, empty := range map[string]node.Observation{
		"no hit":          {},
		"hit, no text":    {Hit: true},
		"hit, blank text": text("  "),
	} {
		t.Run(name, func(t *testing.T) {
			r := newRun(t, placeSpec)
			r.frame(100*time.Millisecond, screen{"Place": text("Clione Lake Cave")})
			fr := r.frame(400*time.Millisecond, screen{"Place": empty})
			if r.value("place.kind") != "dungeon" || r.value("place.name") != "Clione Lake Cave" {
				t.Fatalf("an empty reading changed the place: %v", r.s.Values(r.at))
			}
			if _, changed := fr.Changes["place.kind"]; changed {
				t.Fatalf("changes %v", fr.Changes)
			}
			r.frame(800*time.Millisecond, screen{"Place": empty})
			r.is(`{"field": "place.kind", "eq": "world"}`, Unknown)
			r.is(`{"not": {"field": "place.kind", "eq": "dungeon"}}`, Unknown)
			r.frame(100*time.Millisecond, screen{"Place": text("Lacrima Cliff")})
			r.is(`{"field": "place.kind", "eq": "world"}`, True)
		})
	}
}

// A field that means something by an empty reading says what: no prompt
// shown is "none", a prompt read and not known is the default.
func TestDeclaredEmptyValue(t *testing.T) {
	r := newRun(t, placeSpec)
	r.frame(100*time.Millisecond, screen{"Prompt": text("F Talk")})
	r.is(`{"field": "ui.prompt_kind", "eq": "talk"}`, True)
	r.frame(100*time.Millisecond, screen{})
	r.is(`{"field": "ui.prompt_kind", "eq": "none"}`, True)
	r.frame(100*time.Millisecond, screen{"Prompt": text("F Gather")})
	r.is(`{"field": "ui.prompt_kind", "eq": "other"}`, True)
}

func TestEmptyIsForAMappedEnum(t *testing.T) {
	for name, field := range map[string]string{
		"text":  `{"name": "x", "type": "text", "from": "r", "empty": "none"}`,
		"cases": `{"name": "x", "type": "enum", "empty": "none", "cases": [{"value": "a", "when": {"reading": "r", "is": true}}]}`,
	} {
		var s Spec
		js := `{"readings": [{"name": "r", "node": "R", "kind": "text"}], "fields": [` + field + `]}`
		if err := json.Unmarshal([]byte(js), &s); err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(nil); err == nil || !strings.Contains(err.Error(), "empty") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckEmptyOnly(t *testing.T) {
	s := mustSpec(t, placeSpec)
	for c, bad := range map[string]bool{
		`{"field": "ui.prompt_kind", "eq": "none"}`:                                                                      true,
		`{"field": "ui.prompt_kind", "in": ["none", "talk"]}`:                                                            true,
		`{"not": {"field": "ui.prompt_kind", "eq": "talk"}}`:                                                             true,
		`{"all": [{"field": "place.kind", "eq": "world"}, {"not": {"not": {"field": "ui.prompt_kind", "eq": "none"}}}]}`: true,
		`{"field": "ui.prompt_kind", "eq": "talk"}`:                                                                      false,
		`{"not": {"field": "ui.prompt_kind", "eq": "none"}}`:                                                             false,
		`{"field": "ui.prompt_kind", "known": true}`:                                                                     false,
		`{"field": "place.kind", "eq": "world"}`:                                                                         false,
	} {
		if err := cond(t, c).CheckEmptyOnly(s); (err != nil) != bad {
			t.Errorf("%s: %v", c, err)
		}
	}
	// an empty value that a text read can give too acts on a reading
	s.Fields[2].Default = "none"
	if err := cond(t, `{"field": "ui.prompt_kind", "eq": "none"}`).CheckEmptyOnly(s); err != nil {
		t.Errorf("empty equal to the default: %v", err)
	}
}
