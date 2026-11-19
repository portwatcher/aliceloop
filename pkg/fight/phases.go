package fight

import (
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
	"github.com/portwatcher/aliceloop/pkg/turn"
)

// tapMS is how long a tapped key stays down.
const tapMS = 60

// maxDrops bounds how many targets a select key may pass over.
const maxDrops = 4

// acquire takes a target the way the game gives one: by attacking, which
// selects an enemy nearby, or by its select key. After the profile's
// tries the camera turns a step and it tries again, when the profile
// looks around at all; otherwise it gives up.
//
// With facts that see the enemies in view (Sighted) and a select key, the
// camera first turns smoothly at the nearest one, as a player looks at
// what he is about to select, and a look round ends as soon as one shows.
// When the key then takes nothing, the enemy is beyond the game's reach
// for selecting: the character walks at it, steering by where it shows,
// and tries the key as it goes, until one is selected, the enemy is lost
// from view or the walk has lasted its limit.
func (e *Engine) acquire(dt time.Duration, f Facts, out *Output) {
	t := e.p.Timing
	closing := false
	if e.p.Acquire.Kind == AcquireKey {
		yaw, ok := e.foeAhead(f)
		switch {
		case !ok:
			e.faceFrom, e.missed = never, false
		case e.missed && e.p.Move.Forward != "" && e.closed < closeLimit:
			closing = true
			e.lookLeft = 0
			e.steer(dt, yaw, out)
			if math.Abs(yaw) <= 2*e.faceDeg() {
				out.hold(e.p.Move.Forward)
				e.closed += dt
			}
		case !e.trying:
			if e.lookLeft > 0 {
				// a look round found one: the turn goes on from the look's rate
				e.lookLeft, e.wYaw = 0, e.side*e.sweepV
			}
			if e.faceFrom == never {
				e.faceFrom = e.t
			}
			if (math.Abs(yaw) > e.faceDeg() || e.pitchOff()) && e.t-e.faceFrom < faceLimit {
				e.steer(dt, yaw, out)
				e.steerPitch(dt, out)
				return
			}
			// the crosshair is on it: the key that follows should take it
			e.aimedPick, e.repicks = math.Abs(yaw) <= e.faceDeg(), 0
		}
		if ok && e.faceFrom == never {
			e.faceFrom = e.t // the one chosen is followed through the key's wait
		}
	}
	if e.lookLeft > 0 {
		e.lookLeft -= e.sweep(dt, e.lookLeft, out)
		return
	}
	if !e.trying {
		e.trying, e.tryFrom = true, e.t
		if !closing {
			e.wYaw = 0
		}
		if e.p.Acquire.Kind == AcquireKey {
			out.Taps = append(out.Taps, Tap{Key: e.p.Acquire.Key, HoldMS: tapMS})
		}
	}
	since := e.t - e.tryFrom
	switch e.p.Acquire.Kind {
	case AcquireOnAttack:
		if since < ms(t.TryMS) {
			e.rotate(f, out)
			return
		}
		if since < ms(t.TryMS+t.PauseMS) {
			return
		}
	case AcquireKey:
		if since < ms(t.SelectEveryMS) {
			return
		}
	}
	e.trying = false
	if e.p.Acquire.Kind == AcquireKey && e.faceFrom != never && e.p.Move.Forward != "" && e.closed < closeLimit {
		// the key took nothing with an enemy in view: not a try spent, a walk to make
		e.missed = true
		return
	}
	e.tries++
	limit := e.p.Acquire.Tries
	if e.everTarget && !e.p.has(RoleFoes) && !e.hit() {
		limit = 1 // one look after a kill, not a search
	}
	if e.tries < limit {
		return
	}
	if e.p.Acquire.LookDeg > 0 && e.looked < 360 {
		e.lookLeft, e.tries = e.p.Acquire.LookDeg, 0
		e.looked += e.p.Acquire.LookDeg
		return
	}
	e.gaveUp = true
}

// steer turns the camera at an enemy in view, yaw degrees aside.
func (e *Engine) steer(dt time.Duration, yaw float64, out *Output) {
	var d float64
	e.wYaw, d = turn.Step(e.wYaw, yaw, dt.Seconds(), e.p.Camera.Turn)
	e.turned(e.last, e.pxYaw.Of(d, e.p.Camera.YawPxPerDeg), 0, out)
	e.aimDeg = yaw
	if math.Abs(yaw) > 1 {
		e.side = math.Copysign(1, yaw)
	}
}

// closeLimit bounds walking at enemies the select key does not take, in
// one search: one across a gap, or a plate that is no enemy's after all,
// is given up, and the fight looks elsewhere.
const closeLimit = 8 * time.Second

// faceLimit bounds turning at an enemy in view: one that keeps moving off
// is selected where it is.
const faceLimit = 2 * time.Second

// faceDeg is how near the centre an enemy is before the select key goes.
func (e *Engine) faceDeg() float64 {
	if d := e.p.Camera.FaceDeg; d > 0 {
		return d
	}
	return 5
}

// foeAhead is the yaw still to turn to the enemy in view to select: the
// one followed since the last tick, else the nearest (the tallest mark;
// among marks of a size, the one nearest the centre). ok is false when
// the facts see no enemies.
func (e *Engine) foeAhead(f Facts) (float64, bool) {
	s, sighted := f.(Sighted)
	if !sighted {
		return 0, false
	}
	foes, at, ok := s.Foes()
	if !ok || len(foes) == 0 || e.last.Sub(at) > ms(e.p.Timing.FreshMS) {
		return 0, false
	}
	dyaw, dpitch := e.turnedSince(at)
	pick := -1
	if e.faceFrom != never {
		// the one being turned at: the nearest to where it should be now
		for i, foe := range foes {
			if d := math.Abs(foe.Yaw - dyaw - e.faceYaw); d <= 8 && (pick < 0 || d < math.Abs(foes[pick].Yaw-dyaw-e.faceYaw)) {
				pick = i
			}
		}
	}
	if pick < 0 {
		for i, foe := range foes {
			if pick < 0 || foe.Size > 1.15*foes[pick].Size ||
				foe.Size >= foes[pick].Size/1.15 && math.Abs(foe.Yaw) < math.Abs(foes[pick].Yaw) {
				pick = i
			}
		}
	}
	e.faceYaw = foes[pick].Yaw - dyaw
	e.facePitch, e.faceLow = foes[pick].Pitch-dpitch, foes[pick].HasPitch
	return e.faceYaw, true
}

// turnedSince is how far the mouse turned the camera since a frame
// captured at at could show it.
func (e *Engine) turnedSince(at time.Time) (yaw, pitch float64) {
	shown := at.Add(-ms(e.p.Camera.LagMS))
	for _, cmd := range e.cmds {
		if cmd.at.After(shown) {
			yaw += cmd.yaw
			pitch += cmd.pitch
		}
	}
	return yaw, pitch
}

// drop lets go of a target not to fight. A select key passes on to the
// next enemy, a few times; a game that selects by attacking would take
// the same target again, so the fight ends and the recipe moves on.
func (e *Engine) drop(dt time.Duration, out *Output) {
	if e.lookLeft > 0 {
		e.lookLeft -= e.sweep(dt, e.lookLeft, out)
		return
	}
	if e.p.Acquire.Kind == AcquireKey && e.drops < maxDrops {
		if e.dropAt == never || e.t-e.dropAt >= ms(e.p.Timing.SelectEveryMS) {
			out.Taps = append(out.Taps, Tap{Key: e.p.Acquire.Key, HoldMS: tapMS})
			e.dropAt = e.t
			e.drops++
		}
		return
	}
	if e.p.Acquire.Kind == AcquireKey && e.p.Acquire.LookDeg > 0 && e.dropLooked < 360 {
		// every enemy the key passes to here is one not to fight (beyond
		// the chase): let it go and look elsewhere, as a player turns round
		// when nothing near is in front (live, 2026-11-17: the fight ended
		// on the far one ahead, and the next took it again, never turning)
		e.release(out)
		e.dropping = false
		e.lookLeft = e.p.Acquire.LookDeg
		e.dropLooked += e.p.Acquire.LookDeg
		e.drops, e.dropAt = 0, never
		return
	}
	e.release(out)
	if o := e.history(); o != OutcomeNoFight {
		e.end(o, e.dropCode)
		return
	}
	e.end(OutcomeNoFight, e.dropCode)
}

// release lets the target go with the profile's key, once.
func (e *Engine) release(out *Output) {
	if e.p.Deselect != "" && !e.dropping {
		out.Taps = append(out.Taps, Tap{Key: e.p.Deselect, HoldMS: tapMS})
	}
	e.dropping = true
}

// rotate attacks the way the game has it: its macro's key held, its
// auto-battle switched on, or the engine's own keys in their order.
func (e *Engine) rotate(f Facts, out *Output) {
	switch e.p.Rotation.Kind {
	case RotationHold:
		if e.t >= e.suppressUntil {
			out.hold(e.p.Rotation.Key)
		}
	case RotationToggle:
		if f.Holds(RoleRotationOn) == state.False && (e.toggledAt == never || e.t-e.toggledAt >= time.Second) {
			out.Taps = append(out.Taps, Tap{Key: e.p.Rotation.Key, HoldMS: tapMS})
			e.toggledAt = e.t
		}
	case RotationKeys:
		e.pressFirst(KeyEngage, f, out)
	}
}

// aim turns the camera at the target: its bearing on the frame, less what
// the mouse turned since the frame could show it. It gives the yaw still
// to turn and whether the target was in sight.
func (e *Engine) aim(now time.Time, dt time.Duration, f Facts, out *Output) (float64, bool) {
	c := e.p.Camera
	yaw, pitch, at, ok := f.Bearing()
	if !ok || now.Sub(at) > ms(e.p.Timing.FreshMS) {
		e.wYaw, e.wPitch = 0, 0
		return 0, false
	}
	tyaw, tpitch := e.turnedSince(at)
	yaw, pitch = yaw-tyaw, pitch-tpitch
	var dyaw, dpitch float64
	e.wYaw, dyaw = turn.Step(e.wYaw, yaw, dt.Seconds(), c.Turn)
	dx := e.pxYaw.Of(dyaw, c.YawPxPerDeg)
	dy := 0
	if c.PitchPxPerDeg != 0 {
		pitch = turn.Deadband(pitch, c.PitchBandDeg)
		if l := c.PitchLimitDeg; l > 0 {
			pitch = turn.Clamp(e.pitched+pitch, l) - e.pitched
		}
		e.wPitch, dpitch = turn.Step(e.wPitch, pitch, dt.Seconds(), c.Turn)
		dy = e.pxPitch.Of(dpitch, c.PitchPxPerDeg)
	}
	e.turned(now, dx, dy, out)
	e.aimDeg = yaw
	return yaw, true
}

// watch keeps a following camera on the target while the game walks or
// turns the character. On the screen, the camera aims at its mark. Off
// it a while, beside or behind (live, 2026-11-20: Tab selected an enemy
// behind, the game walked the character there and the camera stayed,
// looking at nothing; the owner: "the camera does not lock on"), it
// looks toward the side the target was last seen on, as a player turns
// to find what they selected: a whole turn at most for one target, so
// one whose mark never shows is not looked for in circles. The look's
// speed carries into the aim, with no stop between them.
func (e *Engine) watch(now time.Time, dt time.Duration, f Facts, out *Output) {
	yaw, seen := e.aimOnLook(now, dt, f, out)
	switch {
	case seen:
		e.bearingSeen, e.swept = e.t, 0
		if math.Abs(yaw) > 1 {
			e.side = math.Copysign(1, yaw)
		}
	case e.t-e.bearingSeen > ms(e.p.Timing.LostMS) && e.swept < 360:
		e.swept += e.sweep(dt, 360-e.swept, out)
	}
}

// aimOnLook is aim, the speed of a look that just found the target carried
// into it: the camera goes on turning, with no stop between the two.
func (e *Engine) aimOnLook(now time.Time, dt time.Duration, f Facts, out *Output) (float64, bool) {
	if _, _, at, ok := f.Bearing(); ok && now.Sub(at) <= ms(e.p.Timing.FreshMS) &&
		e.sweepAt != never && e.t-e.sweepAt <= 3*maxTick/2 {
		e.wYaw, e.sweepAt = e.side*e.sweepV, never
	}
	return e.aim(now, dt, f, out)
}

// turned books a mouse move, so that frames captured before it shows are
// not aimed by twice.
func (e *Engine) turned(now time.Time, dx, dy int, out *Output) {
	if dx == 0 && dy == 0 {
		return
	}
	c := e.p.Camera
	cmd := command{at: now, yaw: float64(dx) / c.YawPxPerDeg}
	if c.PitchPxPerDeg != 0 {
		cmd.pitch = float64(dy) / c.PitchPxPerDeg
		e.pitched += cmd.pitch
	}
	out.DX += dx
	out.DY += dy
	for len(e.cmds) > 0 && now.Sub(e.cmds[0].at) > 2*time.Second {
		e.cmds = e.cmds[1:]
	}
	e.cmds = append(e.cmds, cmd)
}

// sweepRampS is how long a look takes to reach its rate, and to slow from
// it to a stop: a player's flick of the mouse eases in and out, where a
// turn at a constant rate starts and stops with a jolt (live, 2026-11-17).
const sweepRampS = 0.15

// sweep turns the camera toward the side the target was last seen on, at
// most at the look's rate, by at most left degrees; it gives the degrees
// turned. It speeds up from a stop and slows to land on left: a look not
// continued from the last tick starts again from a stop.
func (e *Engine) sweep(dt time.Duration, left float64, out *Output) float64 {
	top := e.p.Camera.LookDegPerS
	accel := top / sweepRampS
	if e.sweepAt == never || e.t-e.sweepAt > 3*maxTick/2 {
		e.sweepV = 0
	}
	e.sweepAt = e.t
	// a tick that came late (a key held the helper's pipe) turns no more
	// than a tick may: one late tick of a look jumped 176 px (live,
	// 2026-11-20); what is left goes on the next
	s := math.Min(dt.Seconds(), turn.MaxTickS)
	v := math.Min(math.Min(e.sweepV+accel*s, top), math.Sqrt(2*accel*left))
	e.sweepV = v
	deg := math.Min(v*s, left)
	e.turned(e.last, e.pxYaw.Of(e.side*deg, e.p.Camera.YawPxPerDeg), 0, out)
	return deg
}

// approach gets the character into reach. The game walks it there when it
// does that itself; otherwise the camera turns at the target and the
// character walks while it is ahead. Only a new nearest distance is
// progress: without one for a while the character unsticks itself, a rung
// at a time, and at last the target is given up as unreachable.
func (e *Engine) approach(now time.Time, dt time.Duration, f Facts, out *Output) {
	p, t := e.p, e.p.Timing
	walking, forward := false, p.Approach.Kind == Manual
	if p.Approach.Kind == Auto {
		key := p.Approach.Key
		if key == "" {
			key = p.Rotation.Key
		}
		out.hold(key)
		walking = true
		if p.Camera.Follow {
			e.watch(now, dt, f, out) // the game walks; the camera watches
		}
	} else if yaw, seen := e.aimOnLook(now, dt, f, out); seen {
		e.bearingSeen, e.swept = e.t, 0
		if math.Abs(yaw) > 1 {
			e.side = math.Copysign(1, yaw)
		}
		walking = math.Abs(yaw) <= p.Camera.FaceDeg
	} else if e.t-e.bearingSeen > ms(t.LostMS) && p.Approach.Key != "" {
		// the target is selected and not on the screen: the game walks
		// there on its key; a following camera looks round for it once
		// (live, 2026-11-20: 23 m behind, the camera stayed on nothing)
		out.hold(p.Approach.Key)
		walking, forward = true, false
		if p.Camera.Follow && e.swept < 360 {
			e.swept += e.sweep(dt, 360-e.swept, out)
		}
	} else if e.t-e.bearingSeen > ms(t.LostMS) {
		// the target is selected and not on the screen: look for it on
		// the side it left by, a whole turn at most
		if e.swept >= 360 {
			e.unreachable(out)
			return
		}
		e.swept += e.sweep(dt, 360-e.swept, out)
	}
	d, read := e.distance(now, f)
	switch {
	case read && (!e.bestSet || d < e.best-0.5):
		e.best, e.bestAt, e.bestSet = d, e.t, true
	case !e.bestSet:
		e.best, e.bestAt, e.bestSet = math.Inf(1), e.t, true
	}
	if read && p.Lead > 0 && d <= p.Reach+p.Lead {
		e.rotate(f, out) // the first blow lands on arrival
	}
	stuck := e.t - e.bestAt
	if stuck > ms(t.UnreachableMS) {
		e.unreachable(out)
		return
	}
	if !walking {
		return
	}
	if forward {
		out.hold(p.Move.Forward)
	}
	if stuck > ms(t.StuckMS) {
		e.unstick(int((stuck-ms(t.StuckMS))/ms(t.RungMS)), out)
	}
}

// unstick is one rung of getting past what stops the walk: a jump, a jump
// again, a step to each side, a step back, and around again.
func (e *Engine) unstick(rung int, out *Output) {
	m := e.p.Move
	first := rung != e.rung
	e.rung = rung
	switch rung % 5 {
	case 0, 1:
		if first && m.Jump != "" {
			out.Taps = append(out.Taps, Tap{Key: m.Jump, HoldMS: tapMS})
		}
	case 2:
		out.hold(m.Left)
	case 3:
		out.hold(m.Right)
	case 4:
		out.letGo(m.Forward)
		out.hold(m.Back)
	}
}

// unreachable gives the target up.
func (e *Engine) unreachable(out *Output) {
	e.release(out)
	e.endBy(CodeUnreachable)
}

// engage attacks, facing the target when the game does not, and watches
// that the hits land: attacking without the target's health falling is a
// fault it tries to mend, a step in first, then another target, and after
// that it gives up.
func (e *Engine) engage(now time.Time, dt time.Duration, f Facts, out *Output) {
	p, t := e.p, e.p.Timing
	facing := true
	if p.Face == Auto && p.Camera.Follow {
		e.watch(now, dt, f, out) // the game turns the character; the camera watches
	}
	if p.Face == Manual {
		yaw, seen := e.aim(now, dt, f, out)
		facing = seen && math.Abs(yaw) <= p.Camera.FaceDeg
		switch {
		case seen:
			if math.Abs(yaw) > 1 {
				e.side = math.Copysign(1, yaw)
			}
			e.bearingSeen, e.swept = e.t, 0
		case e.t-e.bearingSeen > ms(t.LostMS) && e.swept < 360:
			// in reach and not on the screen: beside or behind
			e.swept += e.sweep(dt, 360-e.swept, out)
		}
	}
	e.rotate(f, out)
	if !p.has(RoleTargetHP) {
		return // nothing says whether the hits land
	}
	if e.holds(f, RoleRejectRange, state.False) == state.True {
		e.closeUntil = e.t + ms(t.CloseMS)
	}
	if e.t-e.noDamageFrom > ms(t.NoDamageMS) {
		e.rounds++
		e.noDamageFrom = e.t
		switch {
		case e.rounds == 1 || e.rounds == 2 && p.Deselect == "":
			e.closeUntil = e.t + ms(t.CloseMS)
		case e.rounds == 2:
			e.release(out) // not this one: an obstacle, an invulnerable, a wrong pick
		default:
			e.release(out)
			e.endBy(CodeNoDamage)
			return
		}
	}
	if !e.crept && e.t-e.noDamageFrom > ms(t.FirstHitMS) {
		// in reach by the reading and the first blow has not landed: a
		// distance is read in whole units, and a player steps in until
		// the hits land
		e.crept, e.closeUntil = true, e.t+ms(t.CloseMS)
	}
	if d, read := e.number(now, f, RoleDistance); e.t < e.closeUntil && facing && p.Approach.Kind == Manual && (!read || d >= 2) {
		out.hold(p.Move.Forward) // not into a target the character already stands on
	}
}

// settle looks for evidence that the target that went was killed: its
// health was next to nothing, or the game said so. Without evidence
// within the wait it is counted, as unverified. It does not hold up a
// fight that already has its next target; the loot waits for a quiet
// moment.
func (e *Engine) settle(f Facts) {
	if !e.pendingConfirm {
		return
	}
	killed := e.lostHP && e.lostHPMin <= e.p.Timing.KillHP ||
		e.holds(f, RoleKill, state.False) == state.True
	switch {
	case killed:
		e.kills++
		e.pendingConfirm = false
		if e.p.Loot != "" {
			e.pendingLoot, e.lootFrom, e.lootTap = true, e.t, never
		}
	case e.t-e.confirmFrom >= ms(e.p.Timing.ConfirmMS):
		e.unverified++
		e.pendingConfirm = false
	}
}

// loot presses the loot key until the game says an item was taken or that
// there is none, for a while.
func (e *Engine) loot(f Facts, out *Output) {
	t := e.p.Timing
	if e.holds(f, RoleLoot, state.False) == state.True ||
		e.holds(f, RoleRejectLoot, state.False) == state.True ||
		e.t-e.lootFrom >= ms(t.LootMS) {
		e.pendingLoot = false
		return
	}
	if e.lootTap == never || e.t-e.lootTap >= ms(t.LootEveryMS) {
		out.Taps = append(out.Taps, Tap{Key: e.p.Loot, HoldMS: tapMS})
		e.lootTap = e.t
	}
}

// How an evasion goes: the held keys let go, then a side key held with
// the evade key tapped.
const (
	evadeReleaseMS = 80
	evadeMoveMS    = 350
)

// evadeDue: danger shows, or a heavy hit landed, and the last evasion is
// long enough ago.
func (e *Engine) evadeDue(f Facts) (string, bool) {
	ev := e.p.Evade
	if ev == nil || e.evadeAt != never && e.t-e.evadeAt < ms(ev.MinIntervalMS) {
		return "", false
	}
	if e.holds(f, RoleDanger, state.False) == state.True {
		return "danger shows", true
	}
	if ev.HeavyHit > 0 && len(e.selfHP) > 1 {
		high := e.selfHP[0].v
		for _, s := range e.selfHP {
			high = math.Max(high, s.v)
		}
		if high-e.selfHP[len(e.selfHP)-1].v >= ev.HeavyHit {
			e.selfHP = e.selfHP[:0]
			return "a heavy hit landed", true
		}
	}
	return "", false
}

func (e *Engine) evade(out *Output) {
	ev, m := e.p.Evade, e.p.Move
	since := e.t - e.evadeFrom
	wait := time.Duration(0)
	if ev.Release {
		wait = ms(evadeReleaseMS)
	}
	switch {
	case since < wait:
		// nothing held: the rotation's key is let go before the roll
	case since < wait+ms(evadeMoveMS):
		side := m.Left
		if !e.evadeLeft || side == "" {
			side = m.Right
		}
		if side == "" {
			side = m.Back
		}
		out.hold(side)
		if !e.evadeTapped {
			out.Taps = append(out.Taps, Tap{Key: ev.Key, HoldMS: tapMS})
			e.evadeTapped = true
		}
	default:
		e.evading, e.evadeAt, e.evadeLeft = false, e.t, !e.evadeLeft
	}
}
