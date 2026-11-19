package fight

import (
	"math"
	"time"
)

// Sprint runs the approach now and then, as a player does across open
// ground (the owner, 2026-11-20: rush at the monster, sprinting with Shift
// at times, not walking all the way). The key is held with the walk while
// the target is far, for as long as the stamina lasts, then let go until
// it is back: a few seconds' run, a few seconds' walk. A press is held a
// second at least: a short one is the game's evasion (Aion 2's Shift).
type Sprint struct {
	Key string `json:"key"`
	// StaminaS is how long a run lasts on full stamina (default 4), RestS
	// how long stamina takes to come back (default 6).
	StaminaS float64 `json:"stamina_s,omitempty"`
	RestS    float64 `json:"rest_s,omitempty"`
	// From is the distance a run starts at, and on at; it stops 4 nearer
	// (default 12): a press let go as the walk ends would be an evasion.
	From float64 `json:"from,omitempty"`
}

// sprintMin is the least time the key stays down, or up.
const sprintMin = time.Second

func (s Sprint) withDefaults() Sprint {
	if s.StaminaS <= 0 {
		s.StaminaS = 4
	}
	if s.RestS <= 0 {
		s.RestS = 6
	}
	if s.From <= 0 {
		s.From = 12
	}
	return s
}

// sprinter is a run's stamina and whether the key is down.
type sprinter struct {
	stamina   float64
	on, empty bool
	since     time.Duration
	started   bool
}

// tick advances the stamina by dt and says whether the key is down: want
// is whether a run would help now (far from the target, walking).
func (s *sprinter) tick(t, dt time.Duration, p Sprint, want bool) bool {
	if !s.started {
		s.stamina, s.started, s.since = p.StaminaS, true, t-sprintMin
	}
	if s.on {
		s.stamina -= dt.Seconds()
	} else {
		s.stamina += dt.Seconds() * p.StaminaS / p.RestS
	}
	s.stamina = math.Max(0, math.Min(p.StaminaS, s.stamina))
	switch {
	case s.stamina <= 0:
		s.empty = true
	case s.stamina >= p.StaminaS:
		s.empty = false
	}
	want = want && !s.empty
	if want != s.on && (t-s.since >= sprintMin || s.empty) {
		s.on, s.since = want, t
	}
	return s.on
}

// sprint holds the run's key while the approach walks and the target is
// far enough.
func (e *Engine) sprint(walking bool, d float64, read bool, dt time.Duration, out *Output) {
	sp := e.p.Approach.Sprint
	if sp == nil {
		return
	}
	p := sp.withDefaults()
	far := read && (d >= p.From || e.run.on && d >= p.From-4)
	if e.run.tick(e.t, dt, p, walking && far) {
		out.hold(p.Key)
	}
}
