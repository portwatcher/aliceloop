package state

import (
	"fmt"
	"regexp"
	"slices"
	"sync"
	"time"
)

// Tri is a condition's three-valued result. Unknown is what a stale or
// unknown field, or a reading not read on this frame, gives: a condition
// that authorizes anything must come out True, and Unknown never does.
type Tri int8

const (
	Unknown Tri = iota
	False
	True
)

func (t Tri) String() string { return [...]string{"unknown", "false", "true"}[t] }

func tri(b bool) Tri {
	if b {
		return True
	}
	return False
}

// Cond is a condition on state fields, or, inside an enum's cases, on the
// frame's readings. A leaf names one field or one reading and holds one or
// more predicates, all of which must hold; All, Any and Not combine
// conditions under three-valued logic (All is False if any member is False,
// otherwise Unknown if any is Unknown; Any the converse; Not keeps Unknown).
//
// Field predicates: known (true: the field is known and fresh, never
// Unknown itself), is (a bool), eq and in (an enum's or a text's value),
// min and max (a number's or a gauge's value), min_ratio and max_ratio (a
// gauge's value over its maximum), matches (an RE2 expression on a text),
// age_max_ms (confirmed within), changed_within_ms (its value changed
// within), stable_ms (unchanged for at least), falling_ms and rising_ms (a
// number or gauge below, or above, the highest, or lowest, value it had
// within that window).
//
// Reading predicates (enum cases only): is (the recognition hit), matches
// (its text), min_count and max_count (a colour match's pixel count).
type Cond struct {
	All []Cond `json:"all,omitempty"`
	Any []Cond `json:"any,omitempty"`
	Not *Cond  `json:"not,omitempty"`

	Field   string `json:"field,omitempty"`
	Reading string `json:"reading,omitempty"`

	Known           *bool    `json:"known,omitempty"`
	Is              *bool    `json:"is,omitempty"`
	Eq              *string  `json:"eq,omitempty"`
	In              []string `json:"in,omitempty"`
	Min             *float64 `json:"min,omitempty"`
	Max             *float64 `json:"max,omitempty"`
	MinRatio        *float64 `json:"min_ratio,omitempty"`
	MaxRatio        *float64 `json:"max_ratio,omitempty"`
	Matches         string   `json:"matches,omitempty"`
	AgeMaxMS        int      `json:"age_max_ms,omitempty"`
	ChangedWithinMS int      `json:"changed_within_ms,omitempty"`
	StableMS        int      `json:"stable_ms,omitempty"`
	FallingMS       int      `json:"falling_ms,omitempty"`
	RisingMS        int      `json:"rising_ms,omitempty"`
	MinCount        *int     `json:"min_count,omitempty"`
	MaxCount        *int     `json:"max_count,omitempty"`
}

const maxCondDepth = 8

// Validate checks c against a declaration, as a recipe's AliceState does.
func (c Cond) Validate(s Spec) error {
	fields := map[string]FieldSpec{}
	for _, f := range s.Fields {
		fields[f.Name] = f
	}
	return c.validate(withBuiltins(fields), nil, true)
}

// Fields lists the fields c names, in order of appearance.
func (c Cond) Fields() []string {
	var out []string
	c.walk(func(l Cond) {
		if l.Field != "" && !slices.Contains(out, l.Field) {
			out = append(out, l.Field)
		}
	})
	return out
}

func (c Cond) walk(f func(Cond)) {
	for _, m := range c.All {
		m.walk(f)
	}
	for _, m := range c.Any {
		m.walk(f)
	}
	if c.Not != nil {
		c.Not.walk(f)
	}
	if c.Field != "" || c.Reading != "" {
		f(c)
	}
}

// validate checks c; fields and readings are the names it may refer to
// (nil: none of that kind).
func (c Cond) validate(fields map[string]FieldSpec, readings map[string]ReadingSpec, onFields bool) error {
	return c.validateDepth(fields, readings, onFields, 0)
}

func (c Cond) validateDepth(fields map[string]FieldSpec, readings map[string]ReadingSpec, onFields bool, depth int) error {
	if depth > maxCondDepth {
		return fmt.Errorf("conditions nest deeper than %d", maxCondDepth)
	}
	combos := 0
	if len(c.All) > 0 {
		combos++
	}
	if len(c.Any) > 0 {
		combos++
	}
	if c.Not != nil {
		combos++
	}
	leaf := c.Field != "" || c.Reading != ""
	if combos+boolInt(leaf) != 1 || c.Field != "" && c.Reading != "" {
		return fmt.Errorf("a condition is one of all, any, not, or one field or reading with its predicates")
	}
	for _, m := range append(append([]Cond(nil), c.All...), c.Any...) {
		if err := m.validateDepth(fields, readings, onFields, depth+1); err != nil {
			return err
		}
	}
	if c.Not != nil {
		return c.Not.validateDepth(fields, readings, onFields, depth+1)
	}
	if !leaf {
		return nil
	}
	if c.Matches != "" {
		if _, err := regexp.Compile(c.Matches); err != nil {
			return fmt.Errorf("matches: %w", err)
		}
	}
	if c.Reading != "" {
		if onFields || readings == nil {
			return fmt.Errorf("reading %q: a state condition names fields; readings appear only in an enum's cases", c.Reading)
		}
		if _, ok := readings[c.Reading]; !ok {
			return fmt.Errorf("reading %q is no state reading", c.Reading)
		}
		if c.Is == nil && c.Matches == "" && c.MinCount == nil && c.MaxCount == nil {
			return fmt.Errorf("reading %q needs is, matches, min_count or max_count", c.Reading)
		}
		if c.fieldPredicates() > 0 {
			return fmt.Errorf("reading %q: only is, matches, min_count and max_count apply to a reading", c.Reading)
		}
		return nil
	}
	if !onFields {
		return fmt.Errorf("field %q: an enum's cases are judged on the frame's readings", c.Field)
	}
	f, ok := fields[c.Field]
	if !ok {
		return fmt.Errorf("field %q is not declared", c.Field)
	}
	if c.MinCount != nil || c.MaxCount != nil {
		return fmt.Errorf("field %q: min_count and max_count apply to readings", c.Field)
	}
	if c.fieldPredicates()+boolInt(c.Is != nil)+boolInt(c.Matches != "") == 0 {
		return fmt.Errorf("field %q needs a predicate", c.Field)
	}
	numeric := f.Type == TypeNumber || f.Type == TypeGauge
	switch {
	case c.Is != nil && f.Type != TypeBool:
		return fmt.Errorf("field %q: is applies to a bool", c.Field)
	case (c.Eq != nil || len(c.In) > 0) && f.Type != TypeEnum && f.Type != TypeText:
		return fmt.Errorf("field %q: eq and in apply to an enum or a text", c.Field)
	case c.Matches != "" && f.Type != TypeText && f.Type != TypeEnum:
		return fmt.Errorf("field %q: matches applies to a text or an enum", c.Field)
	case (c.Min != nil || c.Max != nil || c.FallingMS > 0 || c.RisingMS > 0) && !numeric:
		return fmt.Errorf("field %q: min, max, falling_ms and rising_ms apply to a number or a gauge", c.Field)
	case (c.MinRatio != nil || c.MaxRatio != nil) && f.Type != TypeGauge:
		return fmt.Errorf("field %q: min_ratio and max_ratio apply to a gauge", c.Field)
	case c.AgeMaxMS < 0 || c.ChangedWithinMS < 0 || c.StableMS < 0 || c.FallingMS < 0 || c.RisingMS < 0:
		return fmt.Errorf("field %q: durations are not negative", c.Field)
	}
	if f.Type == TypeEnum && (c.Eq != nil || len(c.In) > 0) {
		values := enumValues(f)
		for _, v := range append(append([]string(nil), c.In...), deref(c.Eq)...) {
			if !slices.Contains(values, v) {
				return fmt.Errorf("field %q has no value %q (values: %v)", c.Field, v, values)
			}
		}
	}
	return nil
}

func (c Cond) fieldPredicates() int {
	n := 0
	for _, set := range []bool{c.Known != nil, c.Eq != nil, len(c.In) > 0, c.Min != nil, c.Max != nil, c.MinRatio != nil, c.MaxRatio != nil,
		c.AgeMaxMS > 0, c.ChangedWithinMS > 0, c.StableMS > 0, c.FallingMS > 0, c.RisingMS > 0} {
		n += boolInt(set)
	}
	return n
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func deref(p *string) []string {
	if p == nil {
		return nil
	}
	return []string{*p}
}

func enumValues(f FieldSpec) []string {
	var out []string
	for _, c := range f.Cases {
		out = append(out, c.Value)
	}
	for _, m := range f.Map {
		out = append(out, m.Value)
	}
	for _, v := range []string{f.Default, f.Empty} {
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// view is what a condition is judged against.
type view interface {
	field(name string) (*fieldState, bool)
	reading(name string) (Raw, bool)
	now() time.Time
}

func (c Cond) eval(v view) Tri {
	switch {
	case len(c.All) > 0:
		out := True
		for _, m := range c.All {
			switch m.eval(v) {
			case False:
				return False
			case Unknown:
				out = Unknown
			}
		}
		return out
	case len(c.Any) > 0:
		out := False
		for _, m := range c.Any {
			switch m.eval(v) {
			case True:
				return True
			case Unknown:
				out = Unknown
			}
		}
		return out
	case c.Not != nil:
		switch c.Not.eval(v) {
		case True:
			return False
		case False:
			return True
		}
		return Unknown
	case c.Reading != "":
		return c.evalReading(v)
	}
	return c.evalField(v)
}

func (c Cond) evalReading(v view) Tri {
	r, ok := v.reading(c.Reading)
	if !ok {
		return Unknown
	}
	if c.Is != nil && r.Hit != *c.Is {
		return False
	}
	if c.Matches != "" && (!r.Hit || !compiled(c.Matches).MatchString(r.Text)) {
		return False
	}
	if c.MinCount != nil && r.Count < *c.MinCount || c.MaxCount != nil && r.Count > *c.MaxCount {
		return False
	}
	return True
}

func (c Cond) evalField(v view) Tri {
	fs, ok := v.field(c.Field)
	if !ok {
		return Unknown
	}
	now := v.now()
	known := fs.known(now)
	if c.Known != nil {
		if known != *c.Known {
			return False
		}
		if !known {
			// "known: false" holds, and every other predicate needs a value
			if c.fieldPredicates() == 1 && c.Is == nil && c.Matches == "" {
				return True
			}
			return Unknown
		}
	}
	if !known {
		return Unknown
	}
	ms := func(d int) time.Duration { return time.Duration(d) * time.Millisecond }
	checks := []func() bool{
		func() bool { return c.Is == nil || fs.Value.Bool == *c.Is },
		func() bool { return c.Eq == nil || fs.Value.Text == *c.Eq },
		func() bool { return len(c.In) == 0 || slices.Contains(c.In, fs.Value.Text) },
		func() bool { return c.Matches == "" || compiled(c.Matches).MatchString(fs.Value.Text) },
		func() bool { return c.Min == nil || fs.Value.Num >= *c.Min },
		func() bool { return c.Max == nil || fs.Value.Num <= *c.Max },
		func() bool { return c.MinRatio == nil || fs.Value.Max > 0 && fs.Value.Num/fs.Value.Max >= *c.MinRatio },
		func() bool { return c.MaxRatio == nil || fs.Value.Max > 0 && fs.Value.Num/fs.Value.Max <= *c.MaxRatio },
		func() bool { return c.AgeMaxMS == 0 || now.Sub(fs.Confirmed) <= ms(c.AgeMaxMS) },
		func() bool {
			return c.ChangedWithinMS == 0 || !fs.Changed.IsZero() && now.Sub(fs.Changed) <= ms(c.ChangedWithinMS)
		},
		func() bool { return c.StableMS == 0 || now.Sub(fs.Changed) >= ms(c.StableMS) },
		func() bool { return c.FallingMS == 0 || fs.Value.Num < fs.extreme(now.Add(-ms(c.FallingMS)), true) },
		func() bool { return c.RisingMS == 0 || fs.Value.Num > fs.extreme(now.Add(-ms(c.RisingMS)), false) },
	}
	for _, ok := range checks {
		if !ok() {
			return False
		}
	}
	return True
}

var patterns sync.Map

// compiled returns pattern's compiled expression; Validate has compiled it
// once, so it cannot fail here.
func compiled(pattern string) *regexp.Regexp {
	if re, ok := patterns.Load(pattern); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile(pattern)
	patterns.Store(pattern, re)
	return re
}
