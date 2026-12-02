package follow

import (
	"errors"
	"math"
	"math/rand"
	"sort"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// Replaying a recorded run scores the follower's estimate without the
// game. A live run records the fixes the map gave and the input that was
// sent (aliceloop follow's timeline). A replay gives a fresh follower the
// same input at the same times and some of the fixes, and asks at every
// recorded fix, fed or withheld, where the follower believed the actor to
// be when that frame was captured: the fix is the truth to within its own
// noise. Withholding fixes for a few seconds, thinning them, or putting
// wrong ones among them shows what the estimate does where the game gave
// it less to go by than it happened to on that run.
//
// A replay cannot change what the actor did: the recorded input moved it
// as it did, whatever the replayed follower would have sent instead. So it
// scores the estimate (progress, view, which fixes are believed), not the
// steering; for that there is the simulation (sim.go).

// RecordedFix is a fix of a recorded run: the frame's capture time, when
// the answer arrived, and the answer.
type RecordedFix struct {
	At, Arrived time.Time
	Fix         map3d.Fix
}

// RecordedInput is the input sent over an interval ending at At: the mouse
// pixels, and the forward and sprint keys' state from then on.
type RecordedInput struct {
	At              time.Time
	DX, DY          int
	Forward, Sprint bool
}

// Record is a recorded run, both lists in time order.
type Record struct {
	Fixes  []RecordedFix
	Inputs []RecordedInput
}

// Sent tells the follower what input reached the game at now when its own
// Tick did not decide it (a replay): the mouse move is counted in the view
// and the keys in the progress, as Tick counts what it sends. It returns
// the follower's estimate at now.
func (f *Follower) Sent(now time.Time, dx, dy int, forward, sprint bool) Status {
	dt := 0.0
	if !f.lastTick.IsZero() {
		dt = math.Min(0.2, now.Sub(f.lastTick).Seconds())
	}
	f.lastTick = now
	following := f.started && !f.approaching && !f.reacquire
	if following {
		f.predict(now, dt)
	}
	if f.started && (dx != 0 || dy != 0) {
		up := -dy
		if f.g.InvertPitch {
			up = dy
		}
		c := command{at: now, yaw: float64(dx) / (f.g.YawPxPerDeg / f.yawScale), pitch: float64(up) / (f.g.PitchPxPerDeg / f.pScale)}
		f.cmds = append(f.cmds, c)
		f.yaw += c.yaw
		f.pitch += c.pitch
	}
	f.moving, f.sprinting = forward && following, sprint
	s := f.anchor
	if following {
		s = f.bel.peak()
	}
	here := f.track.At(s)
	return Status{L: s, S: here.T, Mode: here.Mode, YawEst: f.yaw, PitchEst: f.pitch, FixAgeS: now.Sub(f.lastFix).Seconds(),
		Sigma: f.bel.sigma(), Pace: f.pace.walk, Blind: following && f.inBlind(s), Gated: f.gated, Moving: f.moving,
		Approach: f.approaching, Reacquire: f.reacquire, Offset: f.proj.Offset}
}

// Change decides what a replay does with recorded fix i: feed it as it is,
// feed another in its place, or withhold it (false).
type Change func(i int, fix RecordedFix) (map3d.Fix, bool)

// Sample is the estimate against one recorded fix: how far along the path
// the follower believed the actor to be from where the fix put it (map
// units, positive ahead), and how far its view was from the fix's.
type Sample struct {
	At time.Time
	// S is the route time (source seconds) the follower believed it was at.
	S                 float64
	Progress          float64
	Yaw, Pitch        float64
	Sigma             float64
	Fed, Blind, Stale bool // the fix was fed; the stretch is declared blind; the last fed fix was older than the coast time
}

// Trace is a replay's outcome.
type Trace struct {
	Samples []Sample
	Fed     int   // fixes given to the follower
	Gated   int   // of them, set aside for their view
	Wrong   int   // fixes replaced by wrong ones (WrongFixes)
	Fooled  int   // of them, believed: the progress or the view moved to them
	Err     error // what ended following before the record did
}

// Replay gives a new follower the record's input and the fixes change
// lets through, and samples its estimate at every recorded located fix.
func (r Record) Replay(newFollower func() (*Follower, error), change Change) (Trace, error) {
	f, err := newFollower()
	if err != nil {
		return Trace{}, err
	}
	type est struct {
		at         time.Time
		l, y, p, s float64
		blind      bool
	}
	var hist []est
	at := func(t time.Time) (est, bool) {
		i := sort.Search(len(hist), func(i int) bool { return !hist[i].at.Before(t) })
		if i == 0 || i == len(hist) {
			return est{}, false
		}
		a, b := hist[i-1], hist[i]
		u := t.Sub(a.at).Seconds() / math.Max(1e-9, b.at.Sub(a.at).Seconds())
		return est{at: t, l: a.l + u*(b.l-a.l), y: a.y + u*(b.y-a.y), p: a.p + u*(b.p-a.p), s: b.s, blind: b.blind}, true
	}
	var tr Trace
	var lastFed time.Time
	next := 0
	deliver := func(now time.Time) {
		for ; next < len(r.Fixes) && !r.Fixes[next].Arrived.After(now); next++ {
			rf := r.Fixes[next]
			fed, ok := rf.Fix, true
			if change != nil {
				fed, ok = change(next, rf)
			}
			wrong := ok && !sameFix(fed, rf.Fix)
			// the truth first: where was the follower when this frame was captured?
			if e, known := at(rf.At); known && rf.Fix.Located() && len(rf.Fix.Forward) == 3 && f.started && !f.approaching && !f.reacquire {
				cam := [3]float64{rf.Fix.Position[0], rf.Fix.Position[1], rf.Fix.Position[2]}
				pos := f.actor(cam, unit([3]float64{rf.Fix.Forward[0], rf.Fix.Forward[1], rf.Fix.Forward[2]}), math.Max(0, e.l), 0, 0)
				if pr, on := f.track.where(pos, e.l, math.Max(f.from, e.l-20), math.Min(f.to, e.l+20), f.p.FixSigma); on && pr.Offset <= f.p.MaxOffset {
					yaw, pitch := ViewAngles([3]float64{rf.Fix.Forward[0], rf.Fix.Forward[1], rf.Fix.Forward[2]})
					tr.Samples = append(tr.Samples, Sample{At: rf.At, S: f.track.At(e.l).T, Progress: e.l - pr.L, Yaw: Wrap(e.y - yaw), Pitch: e.p - pitch, Sigma: e.s,
						Fed: ok && !wrong, Blind: e.blind, Stale: !lastFed.IsZero() && rf.At.Sub(lastFed).Seconds() > f.p.CoastS})
				}
			}
			if !ok || tr.Err != nil {
				continue
			}
			before, yawBefore, gated := f.bel.peak(), f.yaw, f.gated
			following := f.started && !f.approaching && !f.reacquire
			if err := f.OnFix(fed, rf.At); err != nil {
				tr.Err = err
				continue
			}
			tr.Fed++
			tr.Gated += f.gated - gated
			if fed.Located() {
				lastFed = rf.At
			}
			if wrong {
				tr.Wrong++
				if following && (math.Abs(f.bel.peak()-before) > 2 || math.Abs(Wrap(f.yaw-yawBefore)) > 15) {
					tr.Fooled++
				}
			}
		}
	}
	var prev time.Time
	for _, in := range r.Inputs {
		// a gap in the record is an interruption (a fight, the window left the front)
		if !prev.IsZero() && in.At.Sub(prev) > time.Second {
			f.Interrupted(prev)
			f.Resumed(in.At)
		}
		prev = in.At
		deliver(in.At)
		st := f.Sent(in.At, in.DX, in.DY, in.Forward, in.Sprint)
		hist = append(hist, est{at: in.At, l: st.L, y: st.YawEst, p: st.PitchEst, s: st.Sigma, blind: st.Blind})
	}
	if len(tr.Samples) == 0 && tr.Err == nil {
		return tr, errors.New("follow: the record has no located fix on the leg after the follower started")
	}
	return tr, nil
}

// where is the progress a position stands for, between from and to, for
// scoring an estimate against it. A route that passes by itself (and, with
// a route that gives no arm, a camera's path folded where the author turned
// the view about the actor) has one position beside the track at two
// progresses; the nearest point alone would then call a right estimate
// wrong. Of the track's points no farther from
// pos than the nearest by tol, it takes the one closest to the estimate.
func (t *Track) where(pos [3]float64, estimate, from, to, tol float64) (Projection, bool) {
	near := math.Inf(1)
	for _, p := range t.poses {
		if p.L >= from && p.L <= to {
			near = math.Min(near, dist(pos, p.Pos))
		}
	}
	if math.IsInf(near, 1) {
		return Projection{}, false
	}
	best, gap := 0.0, math.Inf(1)
	for _, p := range t.poses {
		if p.L >= from && p.L <= to && dist(pos, p.Pos) <= near+tol && math.Abs(p.L-estimate) < gap {
			best, gap = p.L, math.Abs(p.L-estimate)
		}
	}
	return t.Project(pos, math.Max(from, best-2*trackStep), math.Min(to, best+2*trackStep))
}

func sameFix(a, b map3d.Fix) bool {
	if a.State != b.State || len(a.Position) != len(b.Position) || len(a.Forward) != len(b.Forward) {
		return false
	}
	for i := range a.Position {
		if a.Position[i] != b.Position[i] {
			return false
		}
	}
	for i := range a.Forward {
		if a.Forward[i] != b.Forward[i] {
			return false
		}
	}
	return true
}

// Thin feeds a fix only when at least every has passed since the last fed.
func Thin(every time.Duration) Change {
	var last time.Time
	return func(_ int, rf RecordedFix) (map3d.Fix, bool) {
		if !last.IsZero() && rf.At.Sub(last) < every {
			return rf.Fix, false
		}
		last = rf.At
		return rf.Fix, true
	}
}

// Withhold feeds every fix but those captured from start for the length.
func Withhold(start time.Time, length time.Duration) Change {
	end := start.Add(length)
	return func(_ int, rf RecordedFix) (map3d.Fix, bool) {
		return rf.Fix, rf.At.Before(start) || !rf.At.Before(end)
	}
}

// WrongFixes replaces one located fix in every with a wrong one: its view
// turned by 60 to 150 degrees and its position anywhere on the track, as a
// frame washed out by an effect or matched to another place gives.
func WrongFixes(track *Track, every int, seed int64) Change {
	rng := rand.New(rand.NewSource(seed))
	n := 0
	return func(_ int, rf RecordedFix) (map3d.Fix, bool) {
		if !rf.Fix.Located() || len(rf.Fix.Forward) != 3 {
			return rf.Fix, true
		}
		if n++; n%every != 0 {
			return rf.Fix, true
		}
		a := (60 + 90*rng.Float64()) * math.Pi / 180
		if rng.Intn(2) == 0 {
			a = -a
		}
		fw, out := rf.Fix.Forward, rf.Fix
		out.Forward = []float64{fw[0]*math.Cos(a) - fw[2]*math.Sin(a), fw[1], fw[0]*math.Sin(a) + fw[2]*math.Cos(a)}
		p := track.At(rng.Float64() * track.Length()).Camera()
		out.Position = []float64{p[0], p[1], p[2]}
		return out, true
	}
}

// Summary is a set of samples in a few numbers: the progress error in map
// units and the view error in degrees, each as median, 90th percentile and
// largest absolute value.
type Summary struct {
	N                        int
	ProgressP50, ProgressP90 float64
	ProgressMax              float64
	// WorstS is the route time of the largest progress error.
	WorstS                    float64
	ViewP50, ViewP90          float64
	SigmaP50                  float64
	Fed, Gated, Wrong, Fooled int
	Err                       string
}

// Summarize reduces the samples keep lets through (nil: all).
func (t Trace) Summarize(keep func(Sample) bool) Summary {
	var prog, view, sig []float64
	worst, worstS := -1.0, 0.0
	for _, s := range t.Samples {
		if keep != nil && !keep(s) {
			continue
		}
		if a := math.Abs(s.Progress); a > worst {
			worst, worstS = a, s.S
		}
		prog = append(prog, math.Abs(s.Progress))
		view = append(view, math.Max(math.Abs(s.Yaw), math.Abs(s.Pitch)))
		sig = append(sig, s.Sigma)
	}
	out := Summary{N: len(prog), Fed: t.Fed, Gated: t.Gated, Wrong: t.Wrong, Fooled: t.Fooled}
	if t.Err != nil {
		out.Err = t.Err.Error()
	}
	if len(prog) == 0 {
		return out
	}
	out.ProgressP50, out.ProgressP90, out.ProgressMax, out.WorstS = quantile(prog, 0.5), quantile(prog, 0.9), quantile(prog, 1), worstS
	out.ViewP50, out.ViewP90, out.SigmaP50 = quantile(view, 0.5), quantile(view, 0.9), quantile(sig, 0.5)
	return out
}

func quantile(v []float64, q float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[int(math.Round(q*float64(len(s)-1)))]
}

// BlindScore is what withholding the fixes for a length does, over every
// place of the record it was tried at: the progress error at the end of the
// blind time (the samples of its last half second), as median, 90th
// percentile and worst over the places.
type BlindScore struct {
	Length          time.Duration
	Places          int
	P50, P90, Worst float64
	// WorstS is the route time of the worst place. Declared counts the
	// places left out because the follower was on a stretch declared blind
	// there: those stretches have no fixes to withhold.
	WorstS   float64
	Declared int
}

// Blind replays the record once per place, withholding the fixes for
// length starting every step, and scores the estimate at the end of each
// blind time.
func (r Record) Blind(newFollower func() (*Follower, error), length, step time.Duration) (BlindScore, error) {
	out := BlindScore{Length: length}
	if len(r.Fixes) == 0 {
		return out, errors.New("follow: the record has no fixes")
	}
	first, last := r.Fixes[0].At.Add(3*time.Second), r.Fixes[len(r.Fixes)-1].At.Add(-length)
	var errs []float64
	for start := first; start.Before(last); start = start.Add(step) {
		tr, err := r.Replay(newFollower, Withhold(start, length))
		if err != nil {
			continue
		}
		end := start.Add(length)
		worst, at, declared, n := 0.0, 0.0, false, 0
		for _, s := range tr.Samples {
			if s.At.Before(end.Add(-500*time.Millisecond)) || !s.At.Before(end) {
				continue
			}
			if a := math.Abs(s.Progress); a >= worst {
				worst, at = a, s.S
			}
			declared, n = declared || s.Blind, n+1
		}
		if n == 0 {
			continue
		}
		if declared {
			out.Declared++
			continue
		}
		if len(errs) == 0 || worst > out.Worst {
			out.Worst, out.WorstS = worst, at
		}
		errs = append(errs, worst)
	}
	if len(errs) == 0 {
		return out, errors.New("follow: no place in the record has fixes at the end of a blind time to score against")
	}
	out.Places, out.P50, out.P90 = len(errs), quantile(errs, 0.5), quantile(errs, 0.9)
	return out, nil
}
