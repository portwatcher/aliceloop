package follow

import (
	"fmt"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// The follower's estimate of its progress (belief.go) has two sources.
//
// What it did itself: while the forward key is down the actor moves along
// the route at the author's pace there, times the ratio the fixes have
// measured so far (predict). The author's video already holds where the
// route is fast and where it is slow, so the prediction holds through a
// stretch without fixes, and a fix every half second serves as well as
// five a second.
//
// What it saw: a fix, taken back to the frame it was captured from; a
// signal that happens only at known points of the route. Neither is
// believed outright. A fix on a stretch declared blind is ignored. A fix
// whose view disagrees with the view the mouse moves predict is set aside
// until a second one agrees with it: a frame washed out by an effect, or
// matched to a look-alike place, gives a pose that fits neither. A fix
// that places the actor elsewhere on the route moves the belief only when
// a few agree (belief.observe).

const (
	// fixFloor is the least a fix's likelihood counts anywhere; openShare
	// the share of the belief opened to the stretch around it before a fix:
	// together they take about three fixes that agree to move the belief to
	// a place it had ruled out.
	fixFloor  = 0.02
	openShare = 0.002
	// A signal is one event the recipe vouches for, not one of many fixes:
	// it counts for much more, anywhere the actor may have got to since
	// the last fix (the stretch a fight may move it over).
	signalFloor = 0.001
	signalOpen  = 0.2
	// paceSigma is how far off the predicted pace may be, as a share of
	// the path covered since the last fix; driftSigma the belief's spread
	// in map units per root second besides.
	paceSigma  = 0.25
	driftSigma = 0.05
	// sprintGuess is the sprint's pace over the walk's until it is measured.
	sprintGuess = 1.3
	// histS is how long the motion's history is kept, to take a fix back to
	// its frame; paceBaseS the least time between the two fixes the pace is
	// measured over (a fix is off by a fraction of a map unit).
	histS     = 5.0
	paceBaseS = 0.6
	// paceMax bounds the pace a measurement may say, over the author's.
	paceMax = 2.5
)

// moved is the motion model's state at a tick: the path it has covered and
// the author's path over the same time while walking and while sprinting.
type moved struct {
	at                time.Time
	odo, walk, sprint float64
}

type signalAt struct {
	name  string
	at    []float64 // path lengths
	sigma float64
}

// pacer is the actor's pace as a share of the author's, walking and
// sprinting, learned from the path between fixes.
type pacer struct {
	walk, sprint float64
	sprintKnown  bool
}

func (p *pacer) rate(sprinting bool) float64 {
	switch {
	case !sprinting:
		return p.walk
	case p.sprintKnown:
		return p.sprint
	}
	return p.walk * sprintGuess
}

// learn takes the path measured between two fixes against the author's
// path over that time, walked and sprinted.
func (p *pacer) learn(measured, walk, sprint float64) {
	// One measurement moves the pace by a third of the way, and none says
	// more than paceMax or less than its inverse: the path between two
	// fixes is a few tenths of a unit off at each end, and a wrong pace
	// carried into a stretch without fixes puts the progress off by its
	// whole length.
	upd := func(v *float64, r, gain float64) { *v += gain * (math.Max(1/paceMax, math.Min(paceMax, r)) - *v) }
	switch {
	case walk+sprint < 0.05 || measured < 0:
	case sprint < walk/4:
		upd(&p.walk, (measured-p.rate(true)*sprint)/walk, 0.3)
	case walk < sprint/4:
		if !p.sprintKnown {
			p.sprint, p.sprintKnown = p.rate(true), true
		}
		upd(&p.sprint, (measured-p.walk*walk)/sprint, 0.3)
	}
}

// predict moves the belief by what the last tick's keys did over dt.
func (f *Follower) predict(now time.Time, dt float64) {
	h := moved{at: now, odo: f.odo}
	if n := len(f.hist); n > 0 {
		h.walk, h.sprint = f.hist[n-1].walk, f.hist[n-1].sprint
	}
	if f.moving && dt > 0 && !f.p.Hold {
		base := f.track.At(f.bel.peak()).Pace * dt
		ds := base * f.pace.rate(f.sprinting)
		before := f.sinceFix
		f.sinceFix += ds
		f.odo += ds
		f.bel.advance(ds)
		f.bel.spread(math.Sqrt(paceSigma*paceSigma*(f.sinceFix*f.sinceFix-before*before) + driftSigma*driftSigma*dt))
		h.odo = f.odo
		if f.sprinting {
			h.sprint += base
		} else {
			h.walk += base
		}
	}
	f.hist = append(f.hist, h)
	if cut := now.Add(-histS * time.Second); f.hist[0].at.Before(cut) && len(f.hist) > 64 {
		i := 0
		for i < len(f.hist)-1 && f.hist[i].at.Before(cut) {
			i++
		}
		f.hist = append(f.hist[:0], f.hist[i:]...)
	}
}

// motionAt is the motion model's state at a past time.
func (f *Follower) motionAt(t time.Time) moved {
	h := f.hist
	if len(h) == 0 {
		return moved{at: t, odo: f.odo}
	}
	for i := len(h) - 1; i > 0; i-- {
		if !h[i-1].at.After(t) {
			a, b := h[i-1], h[i]
			span := b.at.Sub(a.at).Seconds()
			if span <= 0 || !t.After(a.at) {
				return a
			}
			u := math.Min(1, t.Sub(a.at).Seconds()/span)
			return moved{at: t, odo: a.odo + u*(b.odo-a.odo), walk: a.walk + u*(b.walk-a.walk), sprint: a.sprint + u*(b.sprint-a.sprint)}
		}
	}
	return h[0]
}

// inBlind reports whether progress l lies on a stretch declared blind.
func (f *Follower) inBlind(l float64) bool {
	for _, b := range f.blind {
		if l >= b[0] && l < b[1] {
			return true
		}
	}
	return false
}

// OnFix takes the localizer's answer for a frame captured at captured: the
// camera's pose, from which the actor is the route's arm ahead (arm.go).
// Only a located fix moves the estimates, and only one that is believed
// (see above). An actor off the route by more than MaxOffset (at the first
// fix, after an interruption, or on three fixes in a row) walks back to it
// when within ApproachMax; farther, OnFix returns ErrOffRoute.
func (f *Follower) OnFix(fix map3d.Fix, captured time.Time) error {
	if !fix.Located() || len(fix.Forward) != 3 {
		return nil
	}
	cam := [3]float64{fix.Position[0], fix.Position[1], fix.Position[2]}
	fwd := unit([3]float64{fix.Forward[0], fix.Forward[1], fix.Forward[2]})
	yaw, pitch := ViewAngles(fwd)
	following := f.started && !f.reacquire && !f.approaching
	if following {
		if f.inBlind(f.bel.peak()) {
			return nil
		}
		if !f.believeView(yaw, pitch, captured) {
			return nil
		}
	}
	// the fix says where the actor was at its frame; since then it moved on
	since := f.odo - f.motionAt(captured).odo
	if !following {
		since = 0
	}
	from, to := f.window()
	// the fix is the camera's; the route is the actor's (arm.go)
	believed := -1.0
	if following {
		believed = math.Max(0, f.bel.peak()-since)
	}
	pos := f.actor(cam, fwd, believed, from-since, to-since)
	pr, ok := f.track.Project(pos, from-since, to-since)
	if !ok {
		return fmt.Errorf("%w: no route between %.1f and %.1f map units of path", ErrOffRoute, from, to)
	}
	if back, err := f.offRoute(pr, pos, captured); back || err != nil {
		f.view(yaw, pitch, captured)
		return err
	}
	f.misses = 0
	if !f.started || f.reacquire {
		f.started, f.reacquire = true, false
		f.bel.around(pr.L, f.p.FixSigma)
		f.hist, f.sinceFix = nil, 0
		f.lastL, f.lastLAt = pr.L, captured
	} else {
		f.observe(pos, since, from, to)
		// the route's arm where this fix stands (a leg that has just walked
		// back to the route had no belief to take it from)
		armAt := believed
		if armAt < 0 {
			armAt = pr.L
		}
		f.armLearn.add(float64(captured.UnixNano())/1e9, cam, fwd, f.track.At(armAt).Arm)
		// the path between two fixes at least paceBaseS apart, against the
		// author's over that time, teaches the pace. Where the fix stands on
		// the path is taken beside the progress believed: a route that passes
		// by itself has two points near the fix, and the nearest may be the
		// other one.
		at := pr.L
		if w, ok := f.track.where(pos, f.bel.peak()-since, from-since, to-since, f.p.FixSigma); ok {
			at = w.L
		}
		switch dt := captured.Sub(f.lastLAt).Seconds(); {
		case f.lastLAt.IsZero() || dt > histS-1:
			f.lastL, f.lastLAt = at, captured
		case dt >= paceBaseS:
			if !f.p.Hold {
				a, b := f.motionAt(f.lastLAt), f.motionAt(captured)
				f.pace.learn(at-f.lastL, b.walk-a.walk, b.sprint-a.sprint)
			}
			f.lastL, f.lastLAt = at, captured
		}
		f.sinceFix = since
	}
	// the offsets from the route, at the progress now believed
	if p2, ok := f.track.Project(pos, f.bel.peak()-since-peakWindow, f.bel.peak()-since+peakWindow); ok {
		pr = p2
	}
	f.proj, f.pos = pr, pos
	f.view(yaw, pitch, captured)
	return nil
}

// observe updates the belief with a fix at pos, taken since map units of
// path ago: a progress explains it by how far the route there, less the
// path covered since, lies from pos beyond the route's nearest point.
func (f *Follower) observe(pos [3]float64, since, lo, hi float64) {
	b := f.bel
	d2 := make([]float64, len(b.p))
	best := math.Inf(1)
	for i := range d2 {
		d := dist(pos, f.track.At(b.at(i)-since).Pos)
		d2[i] = d * d
		best = math.Min(best, d2[i])
	}
	s2 := 2 * f.p.FixSigma * f.p.FixSigma
	b.observe(func(i int) float64 { return math.Exp(-(d2[i] - best) / s2) }, fixFloor, openShare, lo, hi)
}

// believeView reports whether a fix's view fits the one the mouse moves
// predict for its frame. One that does not is kept; a second fix that
// continues it is believed, since then the camera did turn and the
// prediction was wrong (a cutscene turned it, the gains are far off).
func (f *Follower) believeView(yaw, pitch float64, captured time.Time) bool {
	if f.prevFix == nil {
		return true
	}
	ey, ep, turned := f.yaw, f.pitch, 0.0
	for _, c := range f.cmds {
		if c.at.After(captured) {
			ey, ep = ey-c.yaw, ep-c.pitch
		} else {
			turned += math.Abs(c.yaw) + math.Abs(c.pitch)
		}
	}
	// the gains may be off by a share of what was turned since the last fix
	gate := f.p.HeadingGate + 0.3*turned
	if math.Abs(Wrap(yaw-ey)) <= gate && math.Abs(pitch-ep) <= gate {
		f.pendView = nil
		return true
	}
	if pv := f.pendView; pv != nil {
		var cy, cp float64
		for _, c := range f.cmds {
			if c.at.After(pv.at) && !c.at.After(captured) {
				cy, cp = cy+c.yaw, cp+c.pitch
			}
		}
		if math.Abs(Wrap(yaw-pv.yaw-cy)) <= f.p.HeadingGate && math.Abs(pitch-pv.pitch-cp) <= f.p.HeadingGate {
			f.pendView, f.prevFix = nil, nil // the turn in between teaches the gains nothing
			return true
		}
	}
	f.pendView = &fixView{at: captured, yaw: yaw, pitch: pitch}
	f.gated++
	return false
}

// OnSignal reports that the named signal (Params.Signals) was seen at at:
// the actor is at one of the points of the route where it happens. A name
// the leg does not know is ignored, as is a signal before the first fix or
// while the actor walks back to the route.
func (f *Follower) OnSignal(name string, at time.Time) {
	if !f.started || f.approaching || f.reacquire {
		return
	}
	for _, sg := range f.signals {
		if sg.name != name {
			continue
		}
		since := f.odo - f.motionAt(at).odo
		b := f.bel
		s := b.peak()
		b.observe(func(i int) float64 {
			best := 0.0
			for _, l := range sg.at {
				d := (b.at(i) - since - l) / sg.sigma
				best = math.Max(best, math.Exp(-d*d/2))
			}
			return best
		}, signalFloor, signalOpen, math.Max(f.from, s-reacquireBack), math.Min(f.to, s+reacquireAhead))
		f.sinceFix = math.Min(f.sinceFix, since+sg.sigma)
		return
	}
}
