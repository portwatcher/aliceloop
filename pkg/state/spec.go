// Package state keeps a run's estimated game state: typed fields estimated
// over many frames from a recipe's readings, each with its value, whether it
// is known, when a reading last confirmed it and where it came from
// (docs/state-design.md §4). A recipe declares the readings and the fields
// in its `state` block; the engine knows only the types and the estimators,
// never a game's fields. The package has no dependency on the Maa binding:
// readings arrive through node.Observer, so it is tested without native
// libraries.
package state

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// Field types.
const (
	TypeBool   = "bool"   // a reading's hit
	TypeNumber = "number" // a decimal parsed from a reading's text
	TypeGauge  = "gauge"  // current and maximum: "767/919", or a pixel count against a full count
	TypeEnum   = "enum"   // one of a set of values, by cases on the frame's readings or a text map
	TypeText   = "text"   // a reading's text
)

// Limits keep a declaration and its per-frame cost bounded.
const (
	MaxReadings = 64
	MaxFields   = 96
	maxCases    = 32
	maxMedian   = 9
)

// Spec is a recipe's state block.
//
//	"state": {
//	  "readings": [{"name": "hp", "node": "St.Hp", "kind": "text", "every_ms": 300, "valid_when": {"field": "ui.hud", "is": true}}],
//	  "fields": [{"name": "self.hp", "type": "gauge", "from": "hp", "estimate": {"median": 3, "hold_ms": 3000}}]
//	}
type Spec struct {
	Readings []ReadingSpec  `json:"readings"`
	Fields   []FieldSpec    `json:"fields"`
	Effects  []EffectSpec   `json:"effects,omitempty"`
	Progress []ProgressSpec `json:"progress,omitempty"`
	Stall    *StallSpec     `json:"stall,omitempty"`
}

// ReadingSpec is one observation of the frame: a recognition node of the
// recipe and how often it is read. A reading is read on a frame when at
// least EveryMS passed since it was last read (0: every frame) and its
// ValidWhen holds on the state as estimated so far on that frame (fields
// earlier in the declaration are already updated): a reading of the HUD is
// not read while the HUD is gone.
type ReadingSpec struct {
	Name      string `json:"name"`
	Node      string `json:"node"`
	Kind      string `json:"kind"`
	EveryMS   int    `json:"every_ms,omitempty"`
	ValidWhen *Cond  `json:"valid_when,omitempty"`
}

// FieldSpec is one state field. Name is dotted by convention: ui.screen,
// self.hp, target.distance, task.verb.
//
// From names the reading a bool, number, gauge or text field takes its
// observation from, and an enum mapped by Map. Pattern (number, gauge) is
// an RE2 expression whose first group gives the number, and a gauge's
// second group its maximum; a text's Pattern keeps its first group (or the
// match), and a text it does not match gives no observation; by default a number is the reading's first
// decimal and a gauge "cur/max". Full makes a gauge a pixel count: the
// count at full, so the value is a percentage of 100. Cases (enum) are
// tried in order on the frame's readings; Map (enum) matches From's text;
// Default is the enum's value when the readings it needs were all read and
// nothing matched (absent: no observation); for a Map, when From's text
// was read and no entry matches it. A reading read empty is not a text
// that matches nothing: a text or a mapped enum takes no observation from
// it and holds its value, unless the enum declares Empty, the value an
// empty reading means (a prompt not shown: "none").
type FieldSpec struct {
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	From    string      `json:"from,omitempty"`
	Pattern string      `json:"pattern,omitempty"`
	Full    int         `json:"full,omitempty"`
	Cases   []EnumCase  `json:"cases,omitempty"`
	Map     []TextMatch `json:"map,omitempty"`
	Default string      `json:"default,omitempty"`
	Empty   string      `json:"empty,omitempty"`
	// Earliest makes a Map take the entry whose match starts first in the
	// text instead of the first entry that matches; Latest the one whose
	// last match starts last: a quest tracker's step under its title
	// ("Search Daminu Forest with Robin / Defeat the Kerubar ...").
	Earliest bool `json:"earliest,omitempty"`
	Latest   bool `json:"latest,omitempty"`
	// OCRDigits reads the letters OCR mistakes for digits in a number's
	// match as those digits (O and o as 0, l, I and | as 1): "Om" is 0 m.
	// The pattern's group must admit them.
	OCRDigits    bool     `json:"ocr_digits,omitempty"`
	Estimate     Estimate `json:"estimate,omitempty"`
	InvalidateOn []string `json:"invalidate_on,omitempty"`
}

// EnumCase is one value of an enum and the condition on the frame's
// readings that gives it.
type EnumCase struct {
	Value string `json:"value"`
	When  Cond   `json:"when"`
}

// TextMatch maps a text matching Match (an RE2 expression) to Value.
type TextMatch struct {
	Value string `json:"value"`
	Match string `json:"match"`
}

// Estimate is how observations become the field's value
// (docs/state-design.md §4.3). Every option is off at its zero value
// except HoldMS, whose zero is the default of 2000.
//
//   - Median: the value is the median of the last N numeric observations.
//   - HoldMS: how long a value stays known without a confirming
//     observation; after that it is stale, which no condition takes as true.
//   - MaxRatePerS: a numeric observation that moved faster than this from
//     the known value is rejected, unless AcceptAfter (default 3) such
//     observations in a row agree it moved.
//   - Monotonic "up" or "down": an observation against it is rejected.
//   - Confirm: a new value replaces the current one only after N
//     observations in a row read it (hysteresis, exact readings).
//   - Keep: a known value is replaced only after N observations in a row
//     read another, but a field not known takes its first observation at
//     once: a boss is recognized on its first reading, and one misread
//     does not end it.
//   - TrendMS: how long the accepted values are kept for the falling and
//     rising predicates (default 5000).
type Estimate struct {
	Median      int     `json:"median,omitempty"`
	HoldMS      int     `json:"hold_ms,omitempty"`
	MaxRatePerS float64 `json:"max_rate_per_s,omitempty"`
	AcceptAfter int     `json:"accept_after,omitempty"`
	Monotonic   string  `json:"monotonic,omitempty"`
	Confirm     int     `json:"confirm,omitempty"`
	Keep        int     `json:"keep,omitempty"`
	TrendMS     int     `json:"trend_ms,omitempty"`
}

func (e Estimate) hold() int {
	if e.HoldMS > 0 {
		return e.HoldMS
	}
	return 2000
}

func (e Estimate) trend() int {
	if e.TrendMS > 0 {
		return e.TrendMS
	}
	return 5000
}

func (e Estimate) acceptAfter() int {
	if e.AcceptAfter > 0 {
		return e.AcceptAfter
	}
	return 3
}

// Validate checks the declaration: names, kinds, references between
// readings and fields, patterns and conditions. nodeExists says whether a
// recipe node of that name exists (nil skips the check).
func (s Spec) Validate(nodeExists func(string) bool) error {
	if len(s.Readings) == 0 || len(s.Readings) > MaxReadings {
		return fmt.Errorf("state needs 1–%d readings", MaxReadings)
	}
	if len(s.Fields) == 0 || len(s.Fields) > MaxFields {
		return fmt.Errorf("state needs 1–%d fields", MaxFields)
	}
	readings := map[string]ReadingSpec{}
	for _, r := range s.Readings {
		if !validName(r.Name) || strings.TrimSpace(r.Node) == "" {
			return fmt.Errorf("state reading needs a name and a node: %+v", r)
		}
		if _, dup := readings[r.Name]; dup {
			return fmt.Errorf("duplicate state reading %s", r.Name)
		}
		if !slices.Contains([]string{node.KindText, node.KindNumber, node.KindPresence}, r.Kind) {
			return fmt.Errorf("state reading %s: unknown kind %q", r.Name, r.Kind)
		}
		if r.EveryMS < 0 || r.EveryMS > 600000 {
			return fmt.Errorf("state reading %s: every_ms must be 0–600000", r.Name)
		}
		if nodeExists != nil && !nodeExists(r.Node) {
			return fmt.Errorf("state reading %s refers to undefined node %q", r.Name, r.Node)
		}
		readings[r.Name] = r
	}
	fields := map[string]FieldSpec{}
	for _, f := range s.Fields {
		if err := f.validate(readings, fields); err != nil {
			return fmt.Errorf("state field %s: %w", f.Name, err)
		}
		fields[f.Name] = f
	}
	// a reading's precondition may name any field: fields are updated in
	// order, so one declared later is judged as of the frame before
	for _, r := range s.Readings {
		if r.ValidWhen != nil {
			if err := r.ValidWhen.validate(withBuiltins(fields), nil, true); err != nil {
				return fmt.Errorf("state reading %s valid_when: %w", r.Name, err)
			}
		}
	}
	if err := s.validateAgent(fields); err != nil {
		return err
	}
	for _, f := range s.Fields {
		for _, other := range f.InvalidateOn {
			if _, ok := fields[other]; !ok || other == f.Name {
				return fmt.Errorf("state field %s: invalidate_on names %q, which is no other field", f.Name, other)
			}
		}
	}
	return nil
}

func (f FieldSpec) validate(readings map[string]ReadingSpec, earlier map[string]FieldSpec) error {
	if !validName(f.Name) {
		return fmt.Errorf("invalid name")
	}
	if _, dup := earlier[f.Name]; dup {
		return fmt.Errorf("declared twice")
	}
	needFrom := func() error {
		if _, ok := readings[f.From]; !ok {
			return fmt.Errorf("from names %q, which is no state reading", f.From)
		}
		return nil
	}
	switch f.Type {
	case TypeBool, TypeText:
		if err := needFrom(); err != nil {
			return err
		}
		if f.Pattern != "" {
			if f.Type == TypeBool {
				return fmt.Errorf("a bool takes no pattern")
			}
			if _, err := regexp.Compile(f.Pattern); err != nil {
				return fmt.Errorf("pattern: %w", err)
			}
		}
	case TypeNumber, TypeGauge:
		if err := needFrom(); err != nil {
			return err
		}
		if f.Pattern != "" {
			re, err := regexp.Compile(f.Pattern)
			if err != nil {
				return fmt.Errorf("pattern: %w", err)
			}
			if want := map[string]int{TypeNumber: 1, TypeGauge: 2}[f.Type]; re.NumSubexp() < want && !(f.Type == TypeGauge && f.Full > 0) {
				return fmt.Errorf("pattern needs %d group(s)", want)
			}
		}
		if f.Full < 0 || f.Full > 0 && f.Type != TypeGauge {
			return fmt.Errorf("full is a gauge's pixel count at full")
		}
		if f.OCRDigits && f.Pattern == "" {
			return fmt.Errorf("ocr_digits needs a pattern whose group admits the letters")
		}
	case TypeEnum:
		if (len(f.Cases) == 0) == (len(f.Map) == 0) {
			return fmt.Errorf("an enum needs cases or a map, not both")
		}
		if len(f.Cases)+len(f.Map) > maxCases {
			return fmt.Errorf("at most %d cases", maxCases)
		}
		for _, c := range f.Cases {
			if c.Value == "" {
				return fmt.Errorf("a case needs a value")
			}
			if err := c.When.validate(nil, readings, false); err != nil {
				return fmt.Errorf("case %s: %w", c.Value, err)
			}
		}
		if len(f.Map) > 0 {
			if err := needFrom(); err != nil {
				return err
			}
		}
		if (f.Earliest || f.Latest) && len(f.Map) == 0 || f.Earliest && f.Latest {
			return fmt.Errorf("earliest or latest orders a map's matches, one of them")
		}
		if f.Empty != "" && len(f.Map) == 0 {
			return fmt.Errorf("empty is the value of a mapped enum's empty reading; cases name their readings")
		}
		for _, m := range f.Map {
			if m.Value == "" {
				return fmt.Errorf("a map entry needs a value")
			}
			if _, err := regexp.Compile(m.Match); err != nil {
				return fmt.Errorf("map %s: %w", m.Value, err)
			}
		}
	default:
		return fmt.Errorf("unknown type %q", f.Type)
	}
	if f.Empty != "" && f.Type != TypeEnum {
		return fmt.Errorf("empty is for a mapped enum")
	}
	e := f.Estimate
	numeric := f.Type == TypeNumber || f.Type == TypeGauge
	switch {
	case e.Median < 0 || e.Median > maxMedian:
		return fmt.Errorf("median must be 0–%d", maxMedian)
	case e.Median > 0 && !numeric, e.MaxRatePerS != 0 && !numeric, e.Monotonic != "" && !numeric:
		return fmt.Errorf("median, max_rate_per_s and monotonic are for numbers and gauges")
	case e.HoldMS < 0 || e.HoldMS > 3600000, e.TrendMS < 0 || e.TrendMS > 600000:
		return fmt.Errorf("hold_ms and trend_ms are out of range")
	case e.MaxRatePerS < 0, e.AcceptAfter < 0 || e.AcceptAfter > 20, e.Confirm < 0 || e.Confirm > 20, e.Keep < 0 || e.Keep > 20:
		return fmt.Errorf("max_rate_per_s, accept_after, confirm or keep is out of range")
	case e.Keep > 0 && e.Confirm > 0:
		return fmt.Errorf("confirm and keep are two ways of one thing: give one")
	case e.Monotonic != "" && e.Monotonic != "up" && e.Monotonic != "down":
		return fmt.Errorf("monotonic is up or down")
	}
	return nil
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// Field returns the declared field of that name.
func (s Spec) Field(name string) (FieldSpec, bool) {
	for _, f := range s.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// Nodes lists the recognition nodes the readings name, in order.
func (s Spec) Nodes() []string {
	out := make([]string, 0, len(s.Readings))
	for _, r := range s.Readings {
		out = append(out, r.Node)
	}
	return out
}

// Params are AliceState's parameters: it hits when When is True on the
// state, after the frame being judged has updated it.
//
//	{"when": {"all": [{"field": "ui.screen", "eq": "world"}, {"field": "target.kind", "eq": "enemy"}]}}
type Params struct {
	When Cond `json:"when"`
}
