package fight

import (
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// observe takes in the facts that the fight remembers across ticks.
func (e *Engine) observe(now time.Time, f Facts) {
	sel := f.Holds(RoleTarget)
	e.read = sel != state.Unknown
	switch sel {
	case state.True:
		if !e.present {
			e.newTarget()
		}
		e.present, e.absentFrom = true, never
	case state.False:
		if e.present {
			if e.absentFrom == never {
				e.absentFrom = e.t
			}
			if e.t-e.absentFrom >= ms(e.p.Timing.LostMS) {
				e.lostTarget()
			}
		}
	}
	if e.holds(f, RoleHit, state.False) == state.True {
		e.hitSeen, e.hitAt = true, e.t
	}
	if v, ok := e.number(now, f, RoleSelfHP); ok {
		e.selfHP = append(e.selfHP, sample{e.t, v})
		for len(e.selfHP) > 0 && e.t-e.selfHP[0].at > time.Second {
			e.selfHP = e.selfHP[1:]
		}
	}
	if e.present {
		v, ok := e.number(now, f, RoleTargetHP)
		if ok && e.hpKnown && v > e.hp+switchRise ||
			e.holds(f, RoleTargetChanged, state.False) == state.True && !e.changed {
			// the game put another enemy in the place of the one that
			// went, with no moment without a target between them
			e.lostTarget()
			e.newTarget()
			e.present = true
		}
		e.changed = e.holds(f, RoleTargetChanged, state.False) == state.True
		if ok {
			if e.hpKnown && v < e.hp-0.004 {
				e.damageAt, e.noDamageFrom, e.rounds = e.t, e.t, 0
			}
			if !e.hpKnown || v < e.hpMin {
				e.hpMin = v
			}
			e.hp, e.hpKnown = v, true
		}
		if !e.dropping {
			e.lastFight = e.t
		}
	}
	if e.hit() {
		e.lastFight = e.t
	}
	e.closingRate(f)
	e.settle(f)
	e.confirmKeys(f)
}

// closingRate learns how fast the character closes in from two readings
// of the distance taken while it walked.
func (e *Engine) closingRate(f Facts) {
	if !e.p.has(RoleDistance) {
		return
	}
	v, at, ok := f.Number(RoleDistance)
	if !ok || at.Equal(e.distAt) {
		return
	}
	if dt := at.Sub(e.distAt).Seconds(); e.walking && !e.distAt.IsZero() && dt > 0.05 && dt < 1.5 {
		rate := math.Max(0, math.Min(15, (e.distV-v)/dt))
		if e.closing == 0 {
			e.closing = rate
		} else {
			e.closing = (e.closing + rate) / 2
		}
	}
	e.distV, e.distAt = v, at
}

// distance is the target's distance now: the last reading, less what the
// character walked since its frame. A distance is read late, and a
// character that walks until the reading says "in reach" has run past.
func (e *Engine) distance(now time.Time, f Facts) (float64, bool) {
	d, ok := e.number(now, f, RoleDistance)
	if !ok {
		return 0, false
	}
	_, at, _ := f.Number(RoleDistance)
	return math.Max(0, d-e.closing*e.walkedSince(at, now).Seconds()), true
}

// walked books whether the forward key is held from now on.
func (e *Engine) walked(now time.Time, walking bool) {
	switch {
	case walking && !e.walking:
		e.walkFrom = now
	case !walking && e.walking:
		e.walks = append(e.walks, span{e.walkFrom, now})
		for len(e.walks) > 0 && now.Sub(e.walks[0].to) > 3*time.Second {
			e.walks = e.walks[1:]
		}
	}
	e.walking = walking
}

// walkedSince is how long the character walked forward between at and now.
func (e *Engine) walkedSince(at, now time.Time) time.Duration {
	var d time.Duration
	add := func(from, to time.Time) {
		if from.Before(at) {
			from = at
		}
		if to.After(from) {
			d += to.Sub(from)
		}
	}
	for _, w := range e.walks {
		add(w.from, w.to)
	}
	if e.walking {
		add(e.walkFrom, now)
	}
	return d
}

// switchRise is a rise of the target's health that only another target
// explains.
const switchRise = 0.25

// hit: something hit the character within the last moments.
func (e *Engine) hit() bool { return e.hitSeen && e.t-e.hitAt <= 500*time.Millisecond }

func (e *Engine) newTarget() {
	if e.aimedPick {
		e.checking, e.checkFrom, e.aimedPick = true, e.t, false
	}
	e.everTarget, e.engaged, e.dropping = true, false, false
	e.missed, e.closed, e.faceFrom = false, 0, never // the next search walks afresh
	e.hpKnown, e.hpMin = false, 1
	e.bestSet, e.swept, e.seenAt, e.bearingSeen = false, 0, e.t, e.t
	e.pathing = false
	e.track.reset()
	e.closing, e.distAt = 0, time.Time{}
	e.trying, e.tries, e.looked, e.lookLeft, e.gaveUp = false, 0, 0, 0, false
}

func (e *Engine) lostTarget() {
	e.present, e.absentFrom = false, never
	e.checking, e.retab = false, false
	if e.pendingConfirm {
		// the one before it never showed its evidence
		e.unverified++
		e.pendingConfirm = false
	}
	if e.engaged && !e.dropping {
		e.pendingConfirm, e.confirmFrom = true, e.t
		e.lostHPMin, e.lostHP = e.hpMin, e.hpKnown
	}
	e.engaged, e.dropping = false, false
	e.trying, e.tries = false, 0
}
