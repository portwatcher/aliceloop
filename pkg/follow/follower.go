package follow

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// Gains convert degrees of view into mouse pixels, as calibrated for the
// game: a positive dx turns right, a positive dy looks down unless
// InvertPitch.
type Gains struct {
	YawPxPerDeg   float64 `json:"yaw_px_per_deg"`
	PitchPxPerDeg float64 `json:"pitch_px_per_deg"`
	InvertPitch   bool    `json:"invert_pitch,omitempty"`
}

// Params tune the follower; zero fields take the defaults of Defaults.
type Params struct {
	// From and To bound the stretch of the route to repeat (source-video
	// seconds; To 0 is the end).
	From, To float64
	// Lookahead is how far ahead along the path, in map units, the view is
	// taken from (about half a second of walking).
	Lookahead float64
	// CrossDegPerUnit turns the view back toward the route per map unit
	// off it sideways, up to CrossMaxDeg; VertDegPerUnit and VertMaxDeg do
	// the same with the pitch for height while swimming.
	CrossDegPerUnit, CrossMaxDeg float64
	VertDegPerUnit, VertMaxDeg   float64
	// PitchOffsetDeg is added to the author's pitch: camera settings differ
	// between players.
	PitchOffsetDeg float64
	// Response is the turn rate asked for per degree of the view's error,
	// per second (4: a quarter-second time constant), at most MaxRateDeg a
	// second. The rate speeds up by at most MaxAccelDeg a second squared
	// and slows down at once, so the camera turns smoothly and never
	// overshoots; CorrectionS smooths the turn back toward the route.
	Response, MaxRateDeg, MaxAccelDeg float64
	CorrectionS                       float64
	// DeadbandDeg is the view error left alone: a fix's noise (about a
	// degree live) would otherwise shake the camera.
	DeadbandDeg        float64
	PitchMin, PitchMax float64
	// MaxOffset ends the run when the actor is that far from the route.
	MaxOffset float64
	// CoastS keeps moving on predicted progress after the last fix; after
	// it the actor stops and looks along the route to be placed again, and
	// after StopS without a fix the run ends.
	CoastS, StopS float64
	// TurnInPlaceDeg: a larger yaw error releases forward until it shrinks.
	TurnInPlaceDeg float64
	// Arrive is how close to To along the path counts as arrived.
	Arrive float64
	// Hold aligns the view at the current point of the route without
	// moving: the first live test of the gains.
	Hold bool
	// AdaptGains refines the gains from the turn each fix measures.
	AdaptGains bool
	// ApproachMax is how far from the route, in map units, the actor may be
	// for the follower to walk back to it (ApproachDone close) instead of
	// failing with ErrOffRoute: at the start of a leg that begins where a
	// fight or an interaction left the actor, or after being pushed off.
	ApproachMax, ApproachDone float64
	// SprintS is how long the actor can sprint on full stamina (0: never),
	// SprintRestS how long stamina takes to refill. The follower sprints on
	// straight stretches while the view is on target, and once out of
	// stamina waits for it to refill.
	SprintS, SprintRestS float64
	// FixSigma is how far along the path, in map units, a fix may place the
	// actor from where it is. HeadingGate is how far, in degrees, a fix's
	// view may be from the view the mouse moves predict before the fix is
	// set aside until a second one agrees with it (estimate.go).
	FixSigma, HeadingGate float64
	// ArmRatio is the player's camera arm over the author's: a fix's
	// camera is brought to the actor by the route's arm there times this
	// (arm.go). A player zoomed farther out than the author has a ratio
	// above 1. 0 lets the follower measure it from the leg's own fixes,
	// starting at ArmStart (0: 1), such as the player's arm a calibration
	// measured over the author's.
	ArmRatio, ArmStart float64
	// Blind lists stretches of the route, as [from, to] source seconds,
	// where a frame cannot be trusted to localize (the glow of a ring flown
	// through, a splash): fixes there are ignored and the actor keeps going
	// on the author's views and pace, for at most MaxBlindS seconds.
	Blind     [][2]float64
	MaxBlindS float64
	// Signals are things seen on the screen that happen at known points of
	// the route (OnSignal).
	Signals []Signal
}

// Signal is something a frame can show that happens only at certain points
// of the route: a ring's glow as the actor flies through it, the swim hint
// replacing the ground hint. At lists those points as source seconds; when
// the signal is reported the actor is taken to be at one of them, within
// Sigma map units of path (default 1).
type Signal struct {
	Name  string
	At    []float64
	Sigma float64
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{Lookahead: 1.5, CrossDegPerUnit: 10, CrossMaxDeg: 15, VertDegPerUnit: 8, VertMaxDeg: 15,
	Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, CorrectionS: 0.6, DeadbandDeg: 0.75, SprintRestS: 6, PitchMin: -70, PitchMax: 45, MaxOffset: 10, CoastS: 2.5, StopS: 8,
	TurnInPlaceDeg: 50, Arrive: 1, ApproachMax: 40, ApproachDone: 3, FixSigma: 0.75, HeadingGate: 15, MaxBlindS: 15}

func (p Params) withDefaults() Params {
	d := Defaults
	set := func(v *float64, def float64) {
		if *v == 0 {
			*v = def
		}
	}
	set(&p.Lookahead, d.Lookahead)
	set(&p.CrossDegPerUnit, d.CrossDegPerUnit)
	set(&p.CrossMaxDeg, d.CrossMaxDeg)
	set(&p.VertDegPerUnit, d.VertDegPerUnit)
	set(&p.VertMaxDeg, d.VertMaxDeg)
	set(&p.Response, d.Response)
	set(&p.MaxRateDeg, d.MaxRateDeg)
	set(&p.MaxAccelDeg, d.MaxAccelDeg)
	set(&p.CorrectionS, d.CorrectionS)
	set(&p.SprintRestS, d.SprintRestS)
	set(&p.DeadbandDeg, d.DeadbandDeg)
	set(&p.PitchMin, d.PitchMin)
	set(&p.PitchMax, d.PitchMax)
	set(&p.MaxOffset, d.MaxOffset)
	set(&p.CoastS, d.CoastS)
	set(&p.StopS, d.StopS)
	set(&p.TurnInPlaceDeg, d.TurnInPlaceDeg)
	set(&p.Arrive, d.Arrive)
	set(&p.ApproachMax, d.ApproachMax)
	set(&p.ApproachDone, d.ApproachDone)
	set(&p.FixSigma, d.FixSigma)
	set(&p.HeadingGate, d.HeadingGate)
	set(&p.MaxBlindS, d.MaxBlindS)
	return p
}

// Errors that end a run.
var (
	ErrOffRoute = errors.New("follow: the actor is off the route")
	ErrLost     = errors.New("follow: no fix for too long")
)

// Status is the follower's state at a tick, for the log.
type Status struct {
	S        float64 `json:"s"` // the video time of the progress
	L        float64 `json:"l"` // the progress along the path
	Rate     float64 `json:"rate"`
	Mode     Mode    `json:"mode,omitempty"`
	YawEst   float64 `json:"yaw_est"`
	PitchEst float64 `json:"pitch_est"`
	YawDes   float64 `json:"yaw_des"`
	PitchDes float64 `json:"pitch_des"`
	Lateral  float64 `json:"lateral"`
	Vertical float64 `json:"vertical"`
	Offset   float64 `json:"offset"`
	FixAgeS  float64 `json:"fix_age_s"`
	Coasting bool    `json:"coasting,omitempty"`
	Moving   bool    `json:"moving,omitempty"`
	// Approach says the actor is walking back to the route; Reacquire that
	// it waits for a fix after an interruption.
	Approach  bool    `json:"approach,omitempty"`
	Reacquire bool    `json:"reacquire,omitempty"`
	Sprint    bool    `json:"sprint,omitempty"`
	Stamina   float64 `json:"stamina,omitempty"`
	// Sigma is how wide the belief about the progress is, in map units;
	// Pace the actor's speed as a share of the author's; Blind says the
	// actor is on a stretch declared blind; Gated counts the fixes set
	// aside because their view disagreed with the mouse moves sent.
	Sigma float64 `json:"sigma"`
	Pace  float64 `json:"pace,omitempty"`
	Blind bool    `json:"blind,omitempty"`
	Gated int     `json:"gated,omitempty"`
	// Arm is how far ahead of a fix's camera the actor is taken to be here,
	// in map units; Lateral, Vertical and Offset above are the actor's.
	Arm  float64 `json:"arm,omitempty"`
	Done bool    `json:"done,omitempty"`
}

// Decision is what to do at a tick: mouse pixels to send and whether the
// forward key should be down. Done ends the run, successfully unless Err.
type Decision struct {
	DX, DY  int
	Forward bool
	Sprint  bool // the sprint key down, with forward
	// TakeOff taps the take-off key: the route leaves the ground for a
	// flown stretch here.
	TakeOff bool
	Done    bool
	Err     error
	Status  Status
}

type command struct {
	at         time.Time
	yaw, pitch float64 // degrees the move was expected to turn
}

// Follower repeats a track; feed it fixes with OnFix and act on Tick.
type Follower struct {
	track *Track
	p     Params
	g     Gains

	started  bool
	from, to float64 // path lengths
	// progress: the belief over the leg's path, moved with the actor by the
	// author's pace and corrected by fixes and signals (estimate.go)
	bel       *belief
	pace      pacer
	odo       float64 // path the motion model moved the belief since the start
	sinceFix  float64 // of it, since the frame of the last believed fix
	hist      []moved
	moving    bool // what the last tick asked for: forward, and sprint
	sprinting bool
	lastL     float64 // the last believed fix on the path, and when
	lastLAt   time.Time
	pendView  *fixView // a fix whose view was not believed, waiting for a second
	gated     int
	blind     [][2]float64 // path lengths
	signals   []signalAt
	proj      Projection
	misses    int
	// orientation: the camera's yaw and pitch now
	yaw, pitch       float64
	lastFix          time.Time
	prevFix          *fixView
	cmds             []command
	yawScale, pScale float64 // achieved over commanded turn, learned
	lastTick         time.Time
	blindAt          time.Time // the last tick on a stretch declared blind
	// the turn: rates now (degrees a second), the pixels' fractions not
	// sent yet and the smoothed correction toward the route
	wYaw, wPitch     float64
	carryX, carryY   float64
	corrYaw, corrPit float64
	sprint           sprinter
	lastMode         Mode // the route's mode at the last tick that moved
	// back to the route (approach.go)
	approaching bool
	anchor      float64    // where on the path following stopped (an interruption, a walk back)
	target      Pose       // the route point walked to
	pos         [3]float64 // the actor at the last fix
	armLearn    armLearner // the player's arm over the author's, measured
	reacquire   bool       // no fix since an interruption
}

type fixView struct {
	at         time.Time
	yaw, pitch float64
}

// New is a follower of track with the game's gains.
func New(track *Track, g Gains, p Params) (*Follower, error) {
	if g.YawPxPerDeg <= 0 || g.PitchPxPerDeg <= 0 {
		return nil, errors.New("follow: calibrate the yaw and pitch gains first")
	}
	p = p.withDefaults()
	if !(p.ArmRatio >= 0) || p.ArmRatio > 10 || !(p.ArmStart >= 0) || p.ArmStart > 10 {
		return nil, fmt.Errorf("follow: the arm ratio %v and its start %v are not between 0 and 10", p.ArmRatio, p.ArmStart)
	}
	from, to := track.LAt(p.From), track.Length()
	if p.To > 0 {
		to = track.LAt(p.To)
	}
	if from >= to {
		return nil, fmt.Errorf("follow: from %.1f s is not before to %.1f s on the path", p.From, p.To)
	}
	f := &Follower{track: track, p: p, g: g, from: from, to: to, yawScale: 1, pScale: 1,
		sprint: sprinter{stamina: p.SprintS}, bel: newBelief(from, to), pace: pacer{walk: 1}}
	for _, b := range p.Blind {
		if !(b[1] > b[0]) {
			return nil, fmt.Errorf("follow: blind stretch %v needs from < to", b)
		}
		f.blind = append(f.blind, [2]float64{track.LAt(b[0]), track.LAt(b[1])})
	}
	for _, sg := range p.Signals {
		if sg.Name == "" || len(sg.At) == 0 {
			return nil, errors.New("follow: a signal needs a name and the points of the route where it happens")
		}
		at := signalAt{name: sg.Name, sigma: sg.Sigma}
		if at.sigma <= 0 {
			at.sigma = 1
		}
		for _, t := range sg.At {
			at.at = append(at.at, track.LAt(t))
		}
		f.signals = append(f.signals, at)
	}
	return f, nil
}

// view sets the orientation from a fix: the fix's view plus what the mouse
// turned since its frame.
func (f *Follower) view(yaw, pitch float64, captured time.Time) {
	f.learn(yaw, pitch, captured)
	f.yaw, f.pitch = yaw, pitch
	kept := f.cmds[:0]
	for _, c := range f.cmds {
		if c.at.After(captured) {
			f.yaw += c.yaw
			f.pitch += c.pitch
			kept = append(kept, c)
		}
	}
	f.cmds = kept
	f.lastFix = captured
}

// learn refines the gains from the turn measured between two fixes against
// the turn the mouse moves between them were expected to make.
func (f *Follower) learn(yaw, pitch float64, at time.Time) {
	prev := f.prevFix
	f.prevFix = &fixView{at: at, yaw: yaw, pitch: pitch}
	if !f.p.AdaptGains || prev == nil {
		return
	}
	var cy, cp float64
	for _, c := range f.cmds {
		if c.at.After(prev.at) && !c.at.After(at) {
			cy, cp = cy+c.yaw, cp+c.pitch
		}
	}
	adapt := func(scale *float64, commanded, achieved float64) {
		if math.Abs(commanded) < 10 {
			return
		}
		r := achieved / commanded
		if r < 0.3 || r > 3 {
			return
		}
		*scale = math.Max(0.4, math.Min(2.5, *scale*math.Sqrt(r)))
	}
	adapt(&f.yawScale, cy, Wrap(yaw-prev.yaw))
	if math.Abs(pitch) < 55 && math.Abs(prev.pitch) < 55 {
		adapt(&f.pScale, cp, pitch-prev.pitch)
	}
}

// Tick decides the mouse move and the forward key at now. It assumes the
// caller sends the move: the orientation estimate counts it.
func (f *Follower) Tick(now time.Time) Decision {
	if f.approaching || f.reacquire {
		return f.tickBack(now)
	}
	if !f.started {
		f.lastTick = now
		return Decision{}
	}
	p := f.p
	dt := math.Min(0.2, now.Sub(f.lastTick).Seconds())
	f.lastTick = now
	f.predict(now, dt)
	s := f.bel.peak()
	here := f.track.At(s)
	age := now.Sub(f.lastFix).Seconds()
	blind := f.inBlind(s)
	st := Status{L: s, S: here.T, Rate: here.Pace * f.pace.rate(f.sprinting), YawEst: f.yaw, PitchEst: f.pitch,
		Lateral: f.proj.Lateral, Vertical: f.proj.Vertical, Offset: f.proj.Offset, FixAgeS: age,
		Sigma: f.bel.sigma(), Pace: f.pace.walk, Blind: blind, Gated: f.gated, Arm: f.ArmRatio() * here.Arm}
	// without a fix the actor coasts for CoastS, then stops and looks along
	// the route until StopS; on a stretch declared blind it keeps going,
	// and those times count from where the stretch ends
	wait := age
	if blind {
		f.blindAt = now
	} else if !f.blindAt.IsZero() && f.blindAt.After(f.lastFix) {
		wait = now.Sub(f.blindAt).Seconds()
	}
	limit, coasting := p.StopS, wait <= p.CoastS
	if blind {
		wait, limit, coasting = age, p.MaxBlindS, true
	}
	if wait > limit {
		st.Done = true
		f.moving = false
		return Decision{Done: true, Err: fmt.Errorf("%w: %.1f s", ErrLost, age), Status: st}
	}
	st.Coasting = age > 0.5 && coasting
	if !p.Hold && s >= f.to-p.Arrive && (age < 1 || blind) {
		st.Done = true
		f.moving = false
		return Decision{Done: true, Status: st}
	}
	look := p.Lookahead
	if p.Hold {
		look = 0
	}
	ref := f.track.At(s + look)
	st.Mode = here.Mode
	// the turn back toward the route, smoothed: each fix moves it a little.
	// It fades with the fix's age: the offset it corrects was measured then,
	// and held for long it steers the actor off the other way.
	var cy, cp float64
	if fresh := 1 - age/p.CoastS; coasting && !p.Hold && fresh > 0 {
		cy = fresh * clamp(p.CrossDegPerUnit*f.proj.Lateral, p.CrossMaxDeg)
		if here.Mode.Pitched() {
			cp = fresh * clamp(p.VertDegPerUnit*f.proj.Vertical, p.VertMaxDeg)
		}
	}
	k := math.Min(1, dt/p.CorrectionS)
	f.corrYaw += (cy - f.corrYaw) * k
	f.corrPit += (cp - f.corrPit) * k
	yawDes, pitchDes := ref.Yaw-f.corrYaw, ref.Pitch+p.PitchOffsetDeg-f.corrPit
	pitchDes = math.Max(p.PitchMin, math.Min(p.PitchMax, pitchDes))
	st.YawDes, st.PitchDes = yawDes, pitchDes
	d, ey, ep := f.turn(now, yawDes, pitchDes, dt)
	d.Forward = !p.Hold && coasting && math.Abs(ey) < p.TurnInPlaceDeg
	// sprinting in the air is AION 2's Quick Fly, whose speed effects
	// (a white flash, split colours) blind the localizer: never in flight
	d.Sprint = f.sprint.tick(now, dt, p, d.Forward && age < 1 && math.Abs(ey) < sprintErrDeg &&
		math.Abs(ep) < sprintErrDeg && here.Mode != Fly && f.track.Straight(s, sprintAhead, sprintTurnDeg))
	if d.Forward {
		// the ground gives way to a flight: take off, once
		d.TakeOff = here.Mode == Fly && f.lastMode != "" && f.lastMode != Fly
		f.lastMode = here.Mode
	}
	st.Moving, st.Sprint, st.Stamina = d.Forward, d.Sprint, f.sprint.stamina
	f.moving, f.sprinting = d.Forward, d.Sprint
	d.Status = st
	return d
}

// turn moves the view toward yawDes and pitchDes for one tick: the mouse
// move to send, counted in the orientation estimate, and the errors.
func (f *Follower) turn(now time.Time, yawDes, pitchDes, dt float64) (Decision, float64, float64) {
	ey, ep := Wrap(yawDes-f.yaw), pitchDes-f.pitch
	f.wYaw = f.rate1(f.wYaw, ey, dt)
	f.wPitch = f.rate1(f.wPitch, ep, dt)
	yawPx := f.g.YawPxPerDeg / f.yawScale
	pitchPx := f.g.PitchPxPerDeg / f.pScale
	fx := f.wYaw*dt*yawPx + f.carryX
	fy := f.wPitch*dt*pitchPx + f.carryY
	dx, up := int(math.Round(fx)), int(math.Round(fy))
	f.carryX, f.carryY = fx-float64(dx), fy-float64(up)
	d := Decision{DX: dx, DY: -up}
	if f.g.InvertPitch {
		d.DY = up
	}
	if dx != 0 || up != 0 {
		c := command{at: now, yaw: float64(dx) / yawPx, pitch: float64(up) / pitchPx}
		f.cmds = append(f.cmds, c)
		f.yaw += c.yaw
		f.pitch += c.pitch
	}
	return d, ey, ep
}

// rate1 is the next turn rate for one axis (pkg/turn).
func (f *Follower) rate1(w, e, dt float64) float64 {
	p := f.p
	return turn.Rate(w, e, dt, turn.Params{Response: p.Response, MaxRateDeg: p.MaxRateDeg, MaxAccelDeg: p.MaxAccelDeg, DeadbandDeg: p.DeadbandDeg})
}

func clamp(v, m float64) float64 { return turn.Clamp(v, m) }

// deadband shrinks an error toward zero by db.
func deadband(e, db float64) float64 { return turn.Deadband(e, db) }
