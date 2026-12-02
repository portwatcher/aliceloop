package follow

import (
	"fmt"
	"math"
	"time"
)

// Back to the route. A recipe splits a route at its fights and interactions
// into several follow legs, with the fight or the interaction between them
// (docs/routemap.md); an unplanned fight interrupts a leg through a reflex.
// Either way the actor is wherever the fight left it, maybe facing anywhere
// and some way off the route. The follower then walks it back first: it
// turns toward the route a little ahead of the nearest point and moves until
// it is within ApproachDone, and only then follows the author's views.

// reacquireBack and reacquireAhead bound, in map units of path around the
// progress at the interruption, where a fix after it is looked for: a fight
// may have pushed the actor back or forward, not across the map.
const (
	reacquireBack  = 10.0
	reacquireAhead = 30.0
	// missesBeforeBack is how many fixes in a row off the route, while
	// following, start a walk back (one is a bad fix more often than not).
	missesBeforeBack = 3
)

// window is the stretch of the path, at the time now, a fix is looked for
// on: the whole leg before the first fix; around where the actor stopped
// following after an interruption or while it walks back; else around the
// progress believed, wider the less sure the belief is.
func (f *Follower) window() (float64, float64) {
	switch {
	case !f.started:
		return f.from, f.to
	case f.reacquire || f.approaching:
		return math.Max(f.from, f.anchor-reacquireBack), math.Min(f.to, f.anchor+reacquireAhead)
	default:
		s, w := f.bel.peak(), 2*f.bel.sigma()
		return math.Max(f.from, s-3-w), math.Min(f.to, s+6+w)
	}
}

// offRoute decides what a fix projected at pr means: back says the actor
// walks back to the route (or keeps doing so) instead of following.
func (f *Follower) offRoute(pr Projection, pos [3]float64, captured time.Time) (back bool, err error) {
	p := f.p
	far := pr.Offset > p.MaxOffset
	switch {
	case f.approaching && pr.Offset <= p.ApproachDone:
		f.approaching = false
		return false, nil
	case !far && !f.approaching:
		return false, nil
	case pr.Offset > p.ApproachMax:
		if f.misses++; !f.started || f.reacquire || f.misses >= 5 {
			return false, fmt.Errorf("%w: %.1f map units from it", ErrOffRoute, pr.Offset)
		}
		return true, nil
	case far && f.started && !f.reacquire && !f.approaching:
		if f.misses++; f.misses < missesBeforeBack {
			return true, nil // keep following; the next fixes decide
		}
	}
	// walk back to a point a little ahead of the nearest
	f.misses = 0
	if !f.approaching {
		f.wYaw, f.wPitch, f.corrYaw, f.corrPit = 0, 0, 0, 0
	}
	f.approaching, f.reacquire = true, false
	f.started = true
	f.anchor, f.moving, f.sinceFix, f.hist = pr.L, false, 0, nil
	f.bel.around(pr.L, f.p.FixSigma)
	f.target = f.track.At(math.Min(f.to, pr.L+p.Lookahead))
	f.proj, f.pos = pr, pos
	return true, nil
}

// Interrupted freezes the follower at at, while something else drives the
// actor (a fight, a popup): no progress is predicted until Resumed.
func (f *Follower) Interrupted(at time.Time) {
	if !f.started {
		return
	}
	if !f.reacquire && !f.approaching {
		f.anchor = f.bel.peak()
	}
	f.moving = false
}

// Resumed hands the actor back at now. The follower waits for a fix,
// looks for the actor near where it stopped and walks back first if it is
// off the route; StopS counts from now.
func (f *Follower) Resumed(now time.Time) {
	if !f.started {
		return
	}
	f.reacquire, f.approaching = true, false
	f.lastFix, f.lastTick = now, now
	f.cmds, f.prevFix, f.pendView, f.lastLAt = nil, nil, nil, time.Time{}
	f.armLearn.reset()
	f.wYaw, f.wPitch, f.corrYaw, f.corrPit, f.misses = 0, 0, 0, 0, 0
}

// tickBack is a tick while the actor walks back to the route, or waits for
// a fix after an interruption (no input then: the view is not known).
func (f *Follower) tickBack(now time.Time) Decision {
	p := f.p
	dt := math.Min(0.2, now.Sub(f.lastTick).Seconds())
	f.lastTick = now
	age := now.Sub(f.lastFix).Seconds()
	st := Status{L: f.anchor, S: f.track.At(f.anchor).T, YawEst: f.yaw, PitchEst: f.pitch, Offset: f.proj.Offset,
		FixAgeS: age, Approach: f.approaching, Reacquire: f.reacquire, Gated: f.gated}
	if age > p.StopS {
		st.Done = true
		return Decision{Done: true, Err: fmt.Errorf("%w: %.1f s", ErrLost, age), Status: st}
	}
	if f.reacquire {
		return Decision{Status: st}
	}
	tg := f.target
	st.Mode = tg.Mode
	d := [3]float64{tg.Pos[0] - f.pos[0], tg.Pos[1] - f.pos[1], tg.Pos[2] - f.pos[2]}
	h := math.Hypot(d[0], d[2])
	yawDes := math.Atan2(d[0], -d[2]) * 180 / math.Pi
	yawDes = f.yaw + Wrap(yawDes-f.yaw)
	pitchDes := tg.Pitch + p.PitchOffsetDeg // on land the pitch does not steer
	if tg.Mode.Pitched() {
		pitchDes = math.Atan2(d[1], h) * 180 / math.Pi
	}
	pitchDes = math.Max(p.PitchMin, math.Min(p.PitchMax, pitchDes))
	st.YawDes, st.PitchDes = yawDes, pitchDes
	dec, ey, _ := f.turn(now, yawDes, pitchDes, dt)
	dec.Forward = age <= p.CoastS && math.Abs(ey) < p.TurnInPlaceDeg
	st.Moving = dec.Forward
	dec.Status = st
	return dec
}

// Expected is the route time (source seconds) the follower believes the
// actor is at, for the localizer to prefer that pass of a place the route
// passes twice; not known before the first fix.
func (f *Follower) Expected() (float64, bool) {
	switch {
	case !f.started:
		return 0, false
	case f.reacquire || f.approaching:
		return f.track.At(f.anchor).T, true
	}
	return f.track.At(f.bel.peak()).T, true
}
