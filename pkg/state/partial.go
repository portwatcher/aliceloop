package state

import (
	"slices"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// UpdateFor is Update limited to the fields a condition needs: the named
// ones, the fields whose change invalidates them, and the fields their
// readings' preconditions name. The others keep their values and read
// nothing. A skill that judges a few fields many times a second (a
// fight's target and health) uses it: a whole update reads every due
// reading, ten OCRs and more, a second and more live (2026-11-14).
func (s *Store) UpdateFor(now time.Time, key uint64, o node.Observer, fields []string) Frame {
	return s.update(now, key, o, s.needs(fields))
}

// needs is the closure of fields UpdateFor updates.
func (s *Store) needs(fields []string) map[string]bool {
	readings := map[string]ReadingSpec{}
	for _, r := range s.spec.Readings {
		readings[r.Name] = r
	}
	out := map[string]bool{}
	var add func(string)
	add = func(name string) {
		f, ok := s.fields[name]
		if !ok || out[name] {
			return
		}
		out[name] = true
		for _, other := range f.spec.InvalidateOn {
			add(other)
		}
		for _, r := range f.spec.readings() {
			if v := readings[r].ValidWhen; v != nil {
				for _, n := range v.Fields() {
					add(n)
				}
			}
		}
	}
	for _, name := range slices.Clone(fields) {
		add(name)
	}
	return out
}
