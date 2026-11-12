package state

import (
	"fmt"
	"slices"
)

// EmptyOnly lists the enum values only an empty reading gives: a mapped
// enum's Empty that is neither its Default nor one of its entries. A
// condition that holds on such a value acts on nothing read
// (docs/state-review.md §5).
func (s Spec) EmptyOnly() map[string]string {
	out := map[string]string{}
	for _, f := range s.Fields {
		if f.Empty == "" || f.Empty == f.Default {
			continue
		}
		if slices.ContainsFunc(f.Map, func(m TextMatch) bool { return m.Value == f.Empty }) {
			continue
		}
		out[f.Name] = f.Empty
	}
	return out
}

// CheckEmptyOnly reports a leaf of c that holds when its field has a value
// only an empty reading gives: "eq: none" on it, or "not eq: talk". The
// check is per leaf, so it may report a leaf that the rest of the
// condition rules out; the fix is the same, a reading that shows what the
// condition wants.
func (c Cond) CheckEmptyOnly(s Spec) error {
	only := s.EmptyOnly()
	if len(only) == 0 {
		return nil
	}
	var err error
	c.walkPolarity(true, func(l Cond, positive bool) {
		v, ok := only[l.Field]
		if !ok || err != nil || l.Eq == nil && len(l.In) == 0 && l.Matches == "" {
			return
		}
		holds := (l.Eq == nil || *l.Eq == v) && (len(l.In) == 0 || slices.Contains(l.In, v)) &&
			(l.Matches == "" || compiled(l.Matches).MatchString(v))
		if holds == positive {
			err = fmt.Errorf("the condition holds when %s is %q, which only an empty reading gives: require what a reading shows", l.Field, v)
		}
	})
	return err
}

func (c Cond) walkPolarity(positive bool, f func(Cond, bool)) {
	for _, m := range append(append([]Cond(nil), c.All...), c.Any...) {
		m.walkPolarity(positive, f)
	}
	if c.Not != nil {
		c.Not.walkPolarity(!positive, f)
	}
	if c.Field != "" {
		f(c, positive)
	}
}
