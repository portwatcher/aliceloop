package nav

import (
	"math"
	"strings"
	"time"
)

// TrackerConfig bounds what one fix may change.
type TrackerConfig struct {
	// StuckThreshold is the displacement below which a translating command
	// counts as blocked; StuckTicks such fixes in a row set Stuck.
	StuckThreshold float64
	StuckTicks     int
	// MaxSpeed is the plausible speed of absolute fixes in units per second;
	// zero accepts every fix.
	MaxSpeed float64
}

// Observation is what the tracker needs besides the fix: the command that
// ran since the previous fix, the clock, and the goal the previous error was
// computed against (for chirality calibration).
type Observation struct {
	LastAction    string
	Now           time.Time
	Target        *Point
	PrevError     float64
	PrevDistance  float64
	ArrivalRadius float64
}

// Tracker fuses fixes into position, heading, chirality and stuck state. It
// is the differential-probing core: a forward move's displacement is the
// camera heading, a turn that increases the error flips the chirality, and
// translating commands that do not move the actor count toward Stuck.
type Tracker struct {
	cfg           TrackerConfig
	Position      Point
	PositionKnown bool
	Heading       float64
	HeadingKnown  bool
	Chirality     float64
	Stuck         bool
	Noisy         bool
	// Yaw converts degrees of camera yaw to mouse pixels; it recalibrates
	// from the heading change each turn produced.
	Yaw Gain
	// Speed is units per millisecond of forward hold, learned from walks.
	Speed float64
	// Pitch is the camera's pitch from the last fix that measured it;
	// PitchGain converts degrees of pitch to mouse pixels and recalibrates
	// from the pitch change each command produced.
	Pitch       float64
	PitchKnown  bool
	PitchGain   Gain
	pitchBefore float64
	pitchSent   bool
	stuck       int
	lastTime    time.Time
	rejected    *Point
	walkMS      int
	turnHeading float64
	turnKnown   bool
}

func NewTracker(cfg TrackerConfig, yawPxPerDegree float64) *Tracker {
	return &Tracker{cfg: cfg, Chirality: 1, Yaw: Gain{PerDegree: yawPxPerDegree}}
}

// Observe applies one fix. An implausible jump sets Noisy and leaves the
// state unchanged; a second consistent reading accepts it as a teleport,
// which forgets the heading.
func (t *Tracker) Observe(f Fix, o Observation) {
	t.Noisy = false
	p := f.Position
	accept, jumped := true, false
	if f.Absolute && t.cfg.MaxSpeed > 0 && t.PositionKnown {
		dt := o.Now.Sub(t.lastTime).Seconds()
		if dt <= 0 {
			dt = .001
		}
		if Distance(p, t.Position) > t.cfg.MaxSpeed*dt {
			accept = t.rejected != nil && Distance(p, *t.rejected) <= t.cfg.MaxSpeed*dt
			jumped = accept
			if !accept {
				q := p
				t.rejected = &q
				t.Noisy = true
				return
			}
		}
	}
	if jumped {
		t.HeadingKnown = false
		t.Stuck = false
		t.stuck = 0
	}
	translated := Translates(o.LastAction)
	if t.PositionKnown && !jumped {
		dist := Distance(p, t.Position)
		if f.HeadingKnown {
			t.Heading, t.HeadingKnown = f.Heading, true
		} else if translated {
			if h, ok := DifferentialHeading(t.Position, p); ok {
				t.Heading, t.HeadingKnown = h, true
			}
		}
		if translated {
			if dist < t.cfg.StuckThreshold {
				t.stuck++
			} else {
				t.stuck = 0
			}
			t.Stuck = t.cfg.StuckTicks > 0 && t.stuck >= t.cfg.StuckTicks
			if t.walkMS > 0 && dist >= t.cfg.StuckThreshold {
				speed := dist / float64(t.walkMS)
				if t.Speed == 0 {
					t.Speed = speed
				} else {
					t.Speed = .5*t.Speed + .5*speed
				}
			}
		}
		if o.Target != nil && t.HeadingKnown && strings.HasPrefix(o.LastAction, "turn_") && dist >= .15 && o.PrevDistance > o.ArrivalRadius && Distance(p, *o.Target) > o.ArrivalRadius {
			next := BearingError(p, t.Heading, t.Chirality, *o.Target)
			if math.Abs(next) > math.Abs(o.PrevError)+5 && math.Abs(o.PrevError) > 20 && math.Abs(o.PrevError) < 150 {
				t.Chirality *= -1
			}
		}
		if t.turnKnown && t.HeadingKnown {
			t.Yaw.Achieved(NormalizeDegrees(t.Heading-t.turnHeading) * t.Chirality)
		}
	} else if f.HeadingKnown {
		t.Heading, t.HeadingKnown = f.Heading, true
	}
	if f.PitchKnown {
		if t.pitchSent && t.PitchKnown {
			t.PitchGain.Achieved(f.Pitch - t.pitchBefore)
		}
		t.Pitch, t.PitchKnown = f.Pitch, true
	}
	t.pitchSent, t.PitchGain.pending = false, 0
	t.turnKnown, t.walkMS = false, 0
	t.Yaw.pending = 0
	t.Position = p
	t.PositionKnown = true
	t.lastTime = o.Now
	t.rejected = nil
}

// Commanded records a synthesized command before it runs: the yaw input it
// sends, for gain calibration, and the forward hold, for the speed estimate.
func (t *Tracker) Commanded(yawPx float64, walkMS int) {
	t.walkMS = walkMS
	if yawPx != 0 && t.HeadingKnown {
		t.turnHeading, t.turnKnown = t.Heading, true
		t.Yaw.Commanded(yawPx)
	}
}

// CommandedPitch records the pitch input (positive up) a synthesized
// command sends, to calibrate PitchGain from the next measured pitch.
func (t *Tracker) CommandedPitch(input float64) {
	if input != 0 && t.PitchKnown {
		t.pitchBefore, t.pitchSent = t.Pitch, true
		t.PitchGain.Commanded(input)
	}
}

// Forget drops the position when the frame of reference changes, such as a
// new map target; heading and gains stay valid.
func (t *Tracker) Forget() {
	t.PositionKnown = false
	t.rejected = nil
	t.stuck = 0
	t.Stuck = false
	t.turnKnown, t.walkMS = false, 0
}

// ClearStuck resets the detector after an explicit unstuck response.
func (t *Tracker) ClearStuck() { t.stuck, t.Stuck = 0, false }

// Gain is a self-calibrating actuator gain: input units (mouse pixels, hold
// milliseconds) per degree of achieved rotation. AutoFlip reverses the sign
// when the measured rotation opposes the command; the ground tracker leaves
// that to chirality instead.
type Gain struct {
	PerDegree float64
	Sign      float64
	AutoFlip  bool
	// Noisy measurements (a 3D map pose underwater) need guards; zero
	// values keep the plain behaviour. FlipAfter is how many contrary
	// rotations in a row flip the sign (default 1), MinDeg the smallest
	// rotation that teaches anything (default 2), and MaxStep bounds one
	// update to a factor of the current gain (0: unbounded).
	FlipAfter int
	MinDeg    float64
	MaxStep   float64
	pending   float64
	contrary  int
}

// Input converts a desired rotation into input units.
func (g *Gain) Input(deg float64) float64 {
	sign := g.Sign
	if sign == 0 {
		sign = 1
	}
	return deg * g.PerDegree * sign
}

// Commanded remembers the input sent, to be compared with what it achieved.
func (g *Gain) Commanded(input float64) { g.pending = input }

// Achieved updates the gain from the rotation the last command produced,
// measured in the commanded sense (positive means it went the way asked).
func (g *Gain) Achieved(deg float64) bool {
	in := g.pending
	g.pending = 0
	if in == 0 || math.Abs(deg) < max(2, g.MinDeg) {
		return false
	}
	sign := g.Sign
	if sign == 0 {
		sign = 1
	}
	if (in*sign > 0) != (deg > 0) {
		if g.AutoFlip && math.Abs(deg) > 5 {
			if g.contrary++; g.contrary >= max(1, g.FlipAfter) {
				g.Sign, g.contrary = -sign, 0
			}
		}
		return false
	}
	g.contrary = 0
	measured := math.Abs(in) / math.Abs(deg)
	if g.MaxStep > 1 {
		measured = math.Min(g.PerDegree*g.MaxStep, math.Max(g.PerDegree/g.MaxStep, measured))
	}
	g.PerDegree = math.Min(500, math.Max(.05, .5*g.PerDegree+.5*measured))
	return true
}

// Progress is the readout progress signal: after a translating command the
// distance must shrink by at least Threshold, or the attempt counts toward
// Stuck.
type Progress struct {
	Threshold float64
	Ticks     int
	Stuck     bool
	last      float64
	known     bool
	count     int
}

func (p *Progress) Observe(distance float64, translated bool) {
	if translated && p.known {
		if p.last-distance < p.Threshold {
			p.count++
		} else {
			p.count = 0
		}
		p.Stuck = p.Ticks > 0 && p.count >= p.Ticks
	}
	p.last, p.known = distance, true
}

func (p *Progress) Clear() { p.count, p.Stuck = 0, false }
