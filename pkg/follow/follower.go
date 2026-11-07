package follow

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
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
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{Lookahead: 1.5, CrossDegPerUnit: 10, CrossMaxDeg: 15, VertDegPerUnit: 8, VertMaxDeg: 15,
	Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, CorrectionS: 0.6, DeadbandDeg: 0.75, SprintRestS: 6, PitchMin: -70, PitchMax: 45, MaxOffset: 10, CoastS: 2.5, StopS: 8,
	TurnInPlaceDeg: 50, Arrive: 1, ApproachMax: 40, ApproachDone: 3}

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
	Approach  bool `json:"approach,omitempty"`
	Reacquire bool `json:"reacquire,omitempty"`
	Sprint   bool    `json:"sprint,omitempty"`
	Stamina  float64 `json:"stamina,omitempty"`
	Done     bool    `json:"done,omitempty"`
}

// Decision is what to do at a tick: mouse pixels to send and whether the
// forward key should be down. Done ends the run, successfully unless Err.
type Decision struct {
	DX, DY  int
	Forward bool
	Sprint  bool // the sprint key down, with forward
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
	// progress: path length s measured at sAt, advancing at rate units/s
	s, rate float64
	sAt     time.Time
	lastS   float64
	lastSAt time.Time
	proj    Projection
	misses  int
	// orientation: the camera's yaw and pitch now
	yaw, pitch       float64
	lastFix          time.Time
	prevFix          *fixView
	cmds             []command
	yawScale, pScale float64 // achieved over commanded turn, learned
	lastTick         time.Time
	// the turn: rates now (degrees a second), the pixels' fractions not
	// sent yet and the smoothed correction toward the route
	wYaw, wPitch     float64
	carryX, carryY   float64
	corrYaw, corrPit float64
	sprint           sprinter
	// back to the route (approach.go)
	approaching bool
	target      Pose       // the route point walked to
	pos         [3]float64 // the camera at the last fix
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
	from, to := track.LAt(p.From), track.Length()
	if p.To > 0 {
		to = track.LAt(p.To)
	}
	if from >= to {
		return nil, fmt.Errorf("follow: from %.1f s is not before to %.1f s on the path", p.From, p.To)
	}
	return &Follower{track: track, p: p, g: g, from: from, to: to, yawScale: 1, pScale: 1,
		sprint: sprinter{stamina: p.SprintS}}, nil
}

// OnFix takes the localizer's answer for a frame captured at captured.
// Only a located fix moves the estimates. An actor off the route by more
// than MaxOffset (at the first fix, after an interruption, or on three fixes
// in a row) walks back to it when within ApproachMax; farther, OnFix returns
// ErrOffRoute.
func (f *Follower) OnFix(fix map3d.Fix, captured time.Time) error {
	if !fix.Located() || len(fix.Forward) != 3 {
		return nil
	}
	pos := [3]float64{fix.Position[0], fix.Position[1], fix.Position[2]}
	yaw, pitch := ViewAngles([3]float64{fix.Forward[0], fix.Forward[1], fix.Forward[2]})
	from, to := f.window(captured)
	pr, ok := f.track.Project(pos, from, to)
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
		f.s, f.sAt, f.lastS, f.lastSAt, f.rate = pr.L, captured, pr.L, captured, 0
	} else {
		if dt := captured.Sub(f.lastSAt).Seconds(); dt > 0.2 && !f.p.Hold {
			r := math.Max(0, math.Min(8, (pr.L-f.lastS)/dt))
			f.rate = 0.7*f.rate + 0.3*r
			f.lastS, f.lastSAt = pr.L, captured
		}
		f.s, f.sAt = pr.L, captured
	}
	f.proj, f.pos = pr, pos
	f.view(yaw, pitch, captured)
	return nil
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

func (f *Follower) progressAt(at time.Time) float64 {
	if f.p.Hold {
		return f.s
	}
	return math.Min(f.to, f.s+f.rate*at.Sub(f.sAt).Seconds())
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
	age := now.Sub(f.lastFix).Seconds()
	st := Status{Rate: f.rate, YawEst: f.yaw, PitchEst: f.pitch, Lateral: f.proj.Lateral, Vertical: f.proj.Vertical,
		Offset: f.proj.Offset, FixAgeS: age}
	if age > p.StopS {
		st.Done = true
		return Decision{Done: true, Err: fmt.Errorf("%w: %.1f s", ErrLost, age), Status: st}
	}
	coasting := age <= p.CoastS
	s := f.progressAt(now)
	if !coasting {
		// stop where the last fix put the actor and look along the route there
		s = f.progressAt(f.lastFix.Add(time.Duration(p.CoastS * float64(time.Second))))
	}
	st.L, st.S, st.Coasting = s, f.track.At(s).T, age > 0.5 && coasting
	if !p.Hold && s >= f.to-p.Arrive && age < 1 {
		st.Done = true
		return Decision{Done: true, Status: st}
	}
	look := p.Lookahead
	if p.Hold {
		look = 0
	}
	ref, here := f.track.At(s+look), f.track.At(s)
	st.Mode = here.Mode
	// the turn back toward the route, smoothed: each fix moves it a little
	var cy, cp float64
	if coasting && !p.Hold {
		cy = clamp(p.CrossDegPerUnit*f.proj.Lateral, p.CrossMaxDeg)
		if here.Mode == Swim {
			cp = clamp(p.VertDegPerUnit*f.proj.Vertical, p.VertMaxDeg)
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
	d.Sprint = f.sprint.tick(now, dt, p, d.Forward && age < 1 && math.Abs(ey) < sprintErrDeg &&
		math.Abs(ep) < sprintErrDeg && f.track.Straight(s, sprintAhead, sprintTurnDeg))
	st.Moving, st.Sprint, st.Stamina = d.Forward, d.Sprint, f.sprint.stamina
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

// rate1 is the next turn rate for one axis: the error's share asked for,
// reached with bounded acceleration, never more than closes the error
// within the tick.
func (f *Follower) rate1(w, e, dt float64) float64 {
	p := f.p
	want := clamp(deadband(e, p.DeadbandDeg)*p.Response, p.MaxRateDeg)
	if dt > 0 {
		want = clamp(want, math.Abs(e)/dt)
	}
	if want*w <= 0 || math.Abs(want) <= math.Abs(w) {
		// slowing down or reversing: at once (a reverse starts from rest)
		if want*w <= 0 {
			w = 0
		} else {
			return want
		}
	}
	step := p.MaxAccelDeg * dt
	return w + clamp(want-w, step)
}

func clamp(v, m float64) float64 { return math.Max(-m, math.Min(m, v)) }

// deadband shrinks an error toward zero by db.
func deadband(e, db float64) float64 {
	if math.Abs(e) <= db {
		return 0
	}
	return e - math.Copysign(db, e)
}
