package follow

import (
	"math"
	"time"
)

// Sprinting is safe where the route runs straight ahead and the view is
// already on it: sprintAhead map units of path turning less than
// sprintTurnDeg, with the view within sprintErrDeg.
const (
	sprintAhead   = 4.0
	sprintTurnDeg = 25.0
	sprintErrDeg  = 8.0
	// sprintMinS keeps the key down, or up, at least this long: a short
	// tap of the sprint key is a dodge in some games.
	sprintMinS = 1.0
)

// sprinter models the actor's stamina: it drains while sprinting and
// refills while not, and once empty the actor walks until it is full.
type sprinter struct {
	stamina   float64
	on, empty bool
	since     time.Time
}

func (s *sprinter) tick(now time.Time, dt float64, p Params, ok bool) bool {
	if p.SprintS <= 0 {
		return false
	}
	if s.on {
		s.stamina -= dt
	} else {
		s.stamina += dt * p.SprintS / p.SprintRestS
	}
	s.stamina = math.Max(0, math.Min(p.SprintS, s.stamina))
	switch {
	case s.stamina <= 0:
		s.empty = true
	case s.stamina >= p.SprintS:
		s.empty = false
	}
	want := ok && !s.empty
	held := now.Sub(s.since).Seconds()
	if want != s.on && (held >= sprintMinS || s.empty || s.since.IsZero()) {
		s.on, s.since = want, now
	}
	return s.on
}

// Straight reports whether the track from path length l over ahead units
// turns its view less than deg, in yaw and in pitch.
func (t *Track) Straight(l, ahead, deg float64) bool {
	a := t.At(l)
	for d := 0.5; d <= ahead; d += 0.5 {
		b := t.At(l + d)
		if math.Abs(b.Yaw-a.Yaw) >= deg || math.Abs(b.Pitch-a.Pitch) >= deg {
			return false
		}
	}
	return true
}
