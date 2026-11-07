package combat

import "time"

// A skill's slot is ready while its icon is bright: a cooldown darkens it.
// Each game's icons differ, so unless the spec gives ready_min the fighter
// learns the level from the skill itself: the icon's brightness just
// before a press is its ready level, an icon that falls below 60 % of it
// within a moment of the press went into cooldown, and it is ready again
// once back at 85 %. An icon that never darkens (no cooldown, or a key that
// does nothing) stays ready, and the skill's own interval paces it.
const (
	coolDrop    = 0.6
	coolRecover = 0.85
	coolWatch   = 1500 * time.Millisecond
)

type slotState struct {
	base      float64 // brightness before the last press
	pressedAt time.Time
	cooling   bool
}

// watchSlots follows each learned slot after its press.
func (f *Fighter) watchSlots(ft Features, at time.Time) {
	for i, k := range f.s.Skills {
		if k.Slot == nil || k.ReadyMin > 0 || i >= len(ft.Bright) {
			continue
		}
		s := &f.slots[i]
		b := ft.Bright[i]
		switch {
		case s.cooling && b >= coolRecover*s.base:
			s.cooling = false
		case !s.cooling && !s.pressedAt.IsZero() && at.Sub(s.pressedAt) < coolWatch && b < coolDrop*s.base:
			s.cooling = true
		}
	}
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

// useSkill presses the first skill that may be used now; survive limits
// it to the ones for low health.
func (f *Fighter) useSkill(now time.Time, inReach bool, d *Decision, survive bool) {
	if now.Sub(f.lastPress) < ms(f.p.GapMS) {
		return
	}
	hp := f.f.HP
	for i, k := range f.s.Skills {
		if !f.ready(i) {
			continue
		}
		if t, ok := f.pressed[k.Name]; ok && now.Sub(t) < ms(k.interval()) {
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
		if k.Slot != nil && i < len(f.f.Bright) {
			f.slots[i] = slotState{base: f.f.Bright[i], pressedAt: now}
		}
		d.Press, d.HoldMS = k.Key, k.hold()
		return
	}
}
