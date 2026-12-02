package combat

import (
	"math"
	"time"
)

// A skill's slot is ready while its icon is bright: a cooldown darkens it.
// Each game's icons differ, so unless the spec gives ready_min the fighter
// learns the level from the skill itself. The brightest the icon has
// looked is its ready level (forgotten slowly while it is not cooling, as
// the light changes), so a fight that starts while a skill cools down
// still learns it; an icon that falls below 60 % of that level within a
// moment of a press went into cooldown, and it is ready again once back at
// 85 %.
//
// A press that does not darken the icon is a miss. After two misses in a
// row, with no press ever having darkened it, the slot is unconfirmed: the
// key or the box may be wrong (the icon sat at one brightness while R and
// T were pressed 47 times in 27 s, 2026-11-07), or the skill has no
// cooldown. An unconfirmed skill is only tried again every probeEvery, so
// the other skills and the basic attacks get the presses, until a press
// darkens it; the fight's status names it, for the evidence.
const (
	coolDrop    = 0.6
	coolRecover = 0.85
	coolWatch   = 1500 * time.Millisecond
	// refForgetS is the time constant over which a brighter past fades
	// from the ready level; maxCool re-learns a slot that stayed dark that
	// long (a level a flash over the icon raised too high).
	refForgetS       = 20.0
	maxCool          = 60 * time.Second
	unconfirmedAfter = 2
	probeEvery       = 5 * time.Second
)

type slotState struct {
	ref                 float64 // the ready level: the brightest seen, fading
	seenAt              time.Time
	pressedAt, coolFrom time.Time
	cooling             bool
	dimmed, judged      bool // the last press darkened the icon; its outcome is booked
	misses              int  // presses in a row that did not darken it
	confirmed           bool // a press darkened it: the key and the box are right
}

// watchSlots follows each learned slot: its ready level and its presses.
func (f *Fighter) watchSlots(ft Features, at time.Time) {
	for i, k := range f.s.Skills {
		if k.Slot == nil || k.ReadyMin > 0 || i >= len(ft.Bright) {
			continue
		}
		s := &f.slots[i]
		b := ft.Bright[i]
		switch {
		case b >= s.ref:
			s.ref = b
		case !s.cooling && !s.seenAt.IsZero():
			s.ref -= (s.ref - b) * (1 - math.Exp(-at.Sub(s.seenAt).Seconds()/refForgetS))
		}
		s.seenAt = at
		switch {
		case s.cooling && (b >= coolRecover*s.ref || at.Sub(s.coolFrom) > maxCool):
			s.cooling = false
			s.ref = math.Min(s.ref, b/coolRecover)
		case !s.cooling && !s.pressedAt.IsZero() && at.Sub(s.pressedAt) < coolWatch && b < coolDrop*s.ref:
			s.cooling, s.coolFrom = true, at
			s.dimmed, s.judged, s.confirmed, s.misses = true, true, true, 0
		}
		if !s.pressedAt.IsZero() && at.Sub(s.pressedAt) >= coolWatch {
			s.judge()
		}
	}
}

// judge books the last press's outcome once.
func (s *slotState) judge() {
	if s.pressedAt.IsZero() || s.judged {
		return
	}
	s.judged = true
	if !s.dimmed && !s.confirmed {
		s.misses++
	}
}

// pressed books a press of a learned slot.
func (s *slotState) pressed(now time.Time) {
	s.judge()
	s.pressedAt, s.dimmed, s.judged = now, false, false
}

func (s *slotState) unconfirmed() bool { return !s.confirmed && s.misses >= unconfirmedAfter }

// learned says skill i's readiness is learned from its icon.
func (f *Fighter) learned(i int) bool {
	k := f.s.Skills[i]
	return k.Slot != nil && k.ReadyMin <= 0
}

// ready says whether skill i may be pressed as far as its icon tells.
func (f *Fighter) ready(i int) bool {
	k := f.s.Skills[i]
	switch {
	case k.Slot == nil:
		return true
	case k.ReadyMin > 0:
		return i < len(f.f.Ready) && f.f.Ready[i]
	default:
		return !f.slots[i].cooling
	}
}

// unconfirmed names the learned skills no press has darkened yet after
// unconfirmedAfter of them.
func (f *Fighter) unconfirmed() []string {
	var out []string
	for i, k := range f.s.Skills {
		if f.learned(i) && f.slots[i].unconfirmed() {
			out = append(out, k.Name)
		}
	}
	return out
}

// useSkill presses the first skill that may be used now; survive limits
// it to the ones for low health, inReach allows the ones that need a
// target in reach.
func (f *Fighter) useSkill(now time.Time, inReach bool, d *Decision, survive bool) {
	if !f.fresh || now.Sub(f.lastPress) < ms(f.p.GapMS) {
		return
	}
	hp := f.f.HP
	for i, k := range f.s.Skills {
		if !f.ready(i) {
			continue
		}
		last, ok := f.pressed[k.Name]
		if ok && now.Sub(last) < ms(k.interval()) {
			continue
		}
		if ok && f.learned(i) && f.slots[i].unconfirmed() && now.Sub(last) < probeEvery {
			continue
		}
		if k.HPBelow > 0 && (hp <= 0 || hp >= k.HPBelow) || survive && k.HPBelow == 0 {
			continue
		}
		if !k.NoTarget && !inReach {
			continue
		}
		if k.After != "" {
			t, ok := f.pressed[k.After]
			if !ok || now.Sub(t) > ms(k.WithinMS) {
				continue
			}
		}
		f.pressed[k.Name], f.lastPress = now, now
		if f.learned(i) {
			f.slots[i].pressed(now)
		}
		d.Press, d.HoldMS = k.Key, k.hold()
		return
	}
}
