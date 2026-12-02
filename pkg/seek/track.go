package seek

import (
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// cand is a marker candidate in angle space: its error now (its bearing
// and pitch from the aim point at its frame, less the turns sent since),
// where it was on the frame and its height there.
type cand struct {
	ey, ep float64
	x, y   float64 // share of the frame
	size   float64 // height, share of the frame
	n      int     // frames in a row it was seen (a pending candidate)
	at     time.Time
}

// progress watches whether the marker comes nearer while forward is held:
// it grows, or its direction from where the camera started changes (the
// character passes it by).
type progress struct {
	set              bool
	size             float64
	dirYaw, dirPitch float64
	held             float64 // seconds forward was held since the last progress
}

// Progress: the marker grew by this share, or its direction moved this
// many degrees.
const (
	progressGrow = 1.15
	progressDeg  = 4.0
)

// pendingMaxAge: a candidate not seen again for this long is dropped.
const pendingMaxAge = time.Second

// OnFrame takes a frame captured at at.
func (s *Seeker) OnFrame(f Frame, at time.Time) {
	if !s.awayAt.IsZero() || at.Before(s.resumedAt) {
		return // taken while the game was not in front, or before it came back
	}
	s.waiting = false
	if f.Arrived {
		s.arrivals++
		s.arrived = s.arrived || s.arrivals >= s.p.ArriveFrames
		return
	}
	s.arrivals = 0
	if f.W <= 0 || f.H <= 0 {
		return
	}
	cands := s.candidates(f, at)
	jump := s.p.MaxJump * s.p.HFOVDeg
	if s.seen && at.Sub(s.lostFrom) <= ms(s.p.CoastMS) {
		// tracking: the candidate nearest where the turns carried it
		best, bd := -1, jump
		for i, c := range cands {
			if d := math.Hypot(c.ey-s.yawErr, c.ep-s.pitchErr); d <= bd {
				best, bd = i, d
			}
		}
		if best >= 0 {
			s.take(cands[best])
			return
		}
		// away for a moment: hold the course; what shows elsewhere waits
		// to be confirmed until the course runs out
	}
	s.confirm(cands, jump)
	if !s.seen || at.Sub(s.lostFrom) > ms(s.p.CoastMS) {
		s.adopt()
	}
}

// candidates are the frame's marks in angle space.
func (s *Seeker) candidates(f Frame, at time.Time) []cand {
	// what was turned after the capture is already on its way
	var sy, sp float64
	keep := s.sent[:0]
	for _, c := range s.sent {
		if c.at.After(at) {
			sy, sp = sy+c.yaw, sp+c.pitch
			keep = append(keep, c)
		}
	}
	s.sent = keep
	_, aim := nav.ScreenAngles(0, s.p.AimY*float64(f.H), f.W, f.H, s.p.HFOVDeg)
	out := make([]cand, 0, len(f.Marks))
	for _, m := range f.Marks {
		if m.Empty() {
			continue
		}
		x, y := float64(m.Min.X+m.Max.X)/2, float64(m.Min.Y+m.Max.Y)/2
		bearing, pitch := nav.ScreenAngles(x, y, f.W, f.H, s.p.HFOVDeg)
		out = append(out, cand{ey: bearing - sy, ep: pitch - aim - sp, x: x / float64(f.W), y: y / float64(f.H),
			size: float64(m.Dy()) / float64(f.H), n: 1, at: at})
	}
	return out
}

// confirm matches the candidates to the pending ones: one seen again near
// where the turns carried it counts a frame more; one not seen again is
// dropped, and a new one starts at one frame.
func (s *Seeker) confirm(cands []cand, jump float64) {
	next := make([]cand, 0, len(cands))
	used := make([]bool, len(s.pending))
	for _, c := range cands {
		best, bd := -1, jump
		for i, p := range s.pending {
			if d := math.Hypot(c.ey-p.ey, c.ep-p.ep); !used[i] && d <= bd {
				best, bd = i, d
			}
		}
		if best >= 0 {
			used[best] = true
			c.n = s.pending[best].n + 1
		}
		next = append(next, c)
	}
	s.pending = next
}

// dropStale forgets candidates no frame has shown for a while: frames
// stopped coming, and what they showed is no reason to keep still.
func (s *Seeker) dropStale(now time.Time) {
	keep := s.pending[:0]
	for _, c := range s.pending {
		if now.Sub(c.at) <= pendingMaxAge {
			keep = append(keep, c)
		}
	}
	s.pending = keep
}

// adopt makes the confirmed candidate nearest the aim point the tracked
// marker; it says whether there was one.
func (s *Seeker) adopt() bool {
	best, bd := -1, math.Inf(1)
	for i, c := range s.pending {
		if d := math.Hypot(c.ey, c.ep); c.n >= s.p.ConfirmFrames && d < bd {
			best, bd = i, d
		}
	}
	if best < 0 {
		return false
	}
	s.take(s.pending[best])
	return true
}

func (s *Seeker) take(c cand) {
	s.yawErr, s.pitchErr = c.ey, c.ep
	s.mx, s.my = c.x, c.y
	s.side = math.Copysign(1, c.ey)
	s.seen, s.everSeen, s.lostFrom = true, true, c.at
	s.pending = nil
	// its direction from where the camera started, and its size: progress
	// is either changing
	dy, dp := s.turnedYaw+c.ey, s.turnedPitch+c.ep
	g := &s.prog
	if !g.set || c.size >= g.size*progressGrow || math.Hypot(dy-g.dirYaw, dp-g.dirPitch) >= progressDeg {
		*g = progress{set: true, size: c.size, dirYaw: dy, dirPitch: dp}
	}
}

// Interrupted stops the seeker at now: the game takes no input.
func (s *Seeker) Interrupted(now time.Time) {
	if s.awayAt.IsZero() {
		s.awayAt = now
		s.wYaw, s.wPi = 0, 0
	}
}

// Resumed hands the game back at now. The time away does not count toward
// LostMS, and the seeker waits for a frame captured from now: the view may
// have been turned meanwhile, so the tracked marker is confirmed afresh.
func (s *Seeker) Resumed(now time.Time) {
	if s.awayAt.IsZero() {
		return
	}
	away := now.Sub(s.awayAt)
	s.awayAt, s.resumedAt = time.Time{}, now
	if !s.started.IsZero() {
		s.started = s.started.Add(away)
		s.lostFrom = s.lostFrom.Add(away)
	}
	s.seen, s.pending, s.arrivals, s.waiting = false, nil, 0, true
	s.last = time.Time{}
	s.wYaw, s.wPi = 0, 0
	s.px.Reset()
	s.py.Reset()
	s.sent = s.sent[:0]
}
