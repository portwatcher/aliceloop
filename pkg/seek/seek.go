// Package seek steers toward a marker the game draws on the live screen,
// a quest diamond the character flies or walks at, the way a player does:
// the view turns smoothly until the marker sits ahead (pkg/turn) and the
// forward key stays down while it does. Frames give the marker's
// candidates (a recipe node's boxes); the seeker keeps the one it tracks,
// holds its course through a few frames without it (a flash, a wing in
// front) and searches by turning when it stays away. The leg ends when a
// frame says the character has arrived.
package seek

import (
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/turn"
)

// Params tune a seeker; zero fields take Defaults'.
type Params struct {
	// HFOVDeg is the camera's horizontal field of view: how far a marker
	// off the screen's centre is turned to face it.
	HFOVDeg float64
	// YawPxPerDeg and PitchPxPerDeg are the mouse's gains (aliceloop
	// calibrate); InvertPitch flips the vertical axis.
	YawPxPerDeg, PitchPxPerDeg float64
	InvertPitch                bool
	// Pitch aims the view's pitch at the marker too: flying or swimming,
	// the character moves where the camera looks. Off, only the yaw turns.
	Pitch bool
	// AimY is where the marker is held, as a share of the frame's height
	// from the top (default 0.5): the camera looks over the character.
	AimY float64
	// FaceDeg: forward is held only while the marker is this close to
	// straight ahead (default 15).
	FaceDeg float64
	// CoastMS keeps the course this long after the marker was last seen
	// (default 1500); then the seeker stops and turns SearchDegS degrees a
	// second to find it (default 45), toward the side it was last seen on,
	// and fails after LostMS (default 15000).
	CoastMS, LostMS int
	SearchDegS      float64
	// MaxJump is how far, as a share of the frame's width, the tracked
	// marker may move between two frames and still be the same one
	// (default 0.2); farther, the candidate nearest the aim point is taken.
	MaxJump float64
	Turn    turn.Params
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{HFOVDeg: 75, AimY: 0.5, FaceDeg: 15, CoastMS: 1500, LostMS: 15000, SearchDegS: 45, MaxJump: 0.2,
	Turn: turn.Params{Response: 3, MaxRateDeg: 180, MaxAccelDeg: 540, DeadbandDeg: 1}}

func (p Params) withDefaults() Params {
	d := Defaults
	for _, f := range []struct {
		v   *float64
		def float64
	}{{&p.HFOVDeg, d.HFOVDeg}, {&p.AimY, d.AimY}, {&p.FaceDeg, d.FaceDeg}, {&p.SearchDegS, d.SearchDegS}, {&p.MaxJump, d.MaxJump}} {
		if *f.v == 0 {
			*f.v = f.def
		}
	}
	if p.CoastMS == 0 {
		p.CoastMS = d.CoastMS
	}
	if p.LostMS == 0 {
		p.LostMS = d.LostMS
	}
	if p.Turn == (turn.Params{}) {
		p.Turn = d.Turn
	}
	if p.PitchPxPerDeg == 0 {
		p.PitchPxPerDeg = p.YawPxPerDeg
	}
	return p
}

// Validate checks the parameters after defaults.
func (p Params) Validate() error {
	p = p.withDefaults()
	switch {
	case !(p.YawPxPerDeg > 0) || !(p.PitchPxPerDeg > 0):
		return errors.New("seek needs the mouse's measured yaw (and pitch) pixels per degree")
	case p.HFOVDeg < 20 || p.HFOVDeg > 150:
		return errors.New("seek hfov must be 20–150 degrees")
	case p.AimY <= 0 || p.AimY >= 1 || p.MaxJump <= 0 || p.MaxJump > 1:
		return errors.New("seek aim_y must be inside the frame (0–1) and max_jump 0–1")
	case p.FaceDeg <= 0 || p.FaceDeg > 90 || p.SearchDegS < 0 || p.SearchDegS > 360:
		return errors.New("seek face_deg must be 0–90 and search_deg_s 0–360")
	case p.CoastMS < 0 || p.LostMS < p.CoastMS:
		return errors.New("seek needs 0 <= coast_ms <= lost_ms")
	}
	return nil
}

// Frame is what one capture shows: the marker's candidates in frame
// pixels, the frame's size and whether the character has arrived.
type Frame struct {
	Marks   []image.Rectangle
	W, H    int
	Arrived bool
}

// Status is the seeker's state, for the leg's evidence.
type Status struct {
	Seen      bool    `json:"seen"`
	X         float64 `json:"x,omitempty"` // the tracked marker, share of the frame
	Y         float64 `json:"y,omitempty"`
	YawErr    float64 `json:"yaw_err"`
	PitchErr  float64 `json:"pitch_err"`
	Moving    bool    `json:"moving,omitempty"`
	Searching bool    `json:"searching,omitempty"`
	UnseenS   float64 `json:"unseen_s,omitempty"`
}

// Decision is one control tick: the mouse move to send, whether forward is
// held, and whether the leg is over.
type Decision struct {
	DX, DY  int
	Forward bool
	Done    bool
	Err     error
	Status  Status
}

// ErrLost ends a leg whose marker stayed away for LostMS.
var ErrLost = errors.New("seek: the marker is not on screen")

// Seeker turns toward the marker it tracks; feed it frames with OnFrame
// and act on Tick.
type Seeker struct {
	p Params

	started   time.Time
	seen      bool
	seenAt    time.Time
	mx, my    float64 // the tracked marker, share of the frame
	yawErr    float64 // the marker's error now: its error at the frame less the turns sent since
	pitchErr  float64
	arrived   bool
	side      float64 // the side the marker was last seen on: 1 right, -1 left
	wYaw, wPi float64 // turn rates, degrees a second
	px, py    turn.Pixels
	last      time.Time
	sent      []sent // turns sent, to take out of a frame captured before them
}

type sent struct {
	at         time.Time
	yaw, pitch float64
}

// New is a seeker with p (defaults filled in).
func New(p Params) (*Seeker, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &Seeker{p: p.withDefaults()}, nil
}

// OnFrame takes a frame captured at at.
func (s *Seeker) OnFrame(f Frame, at time.Time) {
	if f.Arrived {
		s.arrived = true
		return
	}
	if f.W <= 0 || f.H <= 0 || len(f.Marks) == 0 {
		return
	}
	var best image.Rectangle
	bd := math.Inf(1)
	tracking := s.seen && at.Sub(s.seenAt) <= time.Duration(s.p.CoastMS)*time.Millisecond
	for _, m := range f.Marks {
		cx, cy := (float64(m.Min.X+m.Max.X)/2)/float64(f.W), (float64(m.Min.Y+m.Max.Y)/2)/float64(f.H)
		ax, ay := 0.5, s.p.AimY
		if tracking {
			ax, ay = s.mx, s.my
		}
		d := math.Hypot((cx-ax)*float64(f.W), (cy-ay)*float64(f.H)) / float64(f.W)
		if d < bd {
			best, bd = m, d
		}
	}
	if tracking && bd > s.p.MaxJump {
		// a different marker, or a false one: the nearest to the aim point
		s.seen = false
		s.OnFrame(f, at)
		return
	}
	s.mx = (float64(best.Min.X+best.Max.X) / 2) / float64(f.W)
	s.my = (float64(best.Min.Y+best.Max.Y) / 2) / float64(f.H)
	bearing, pitch := nav.ScreenAngles(s.mx*float64(f.W), s.my*float64(f.H), f.W, f.H, s.p.HFOVDeg)
	_, aim := nav.ScreenAngles(0, s.p.AimY*float64(f.H), f.W, f.H, s.p.HFOVDeg)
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
	s.yawErr, s.pitchErr = bearing-sy, pitch-aim-sp
	s.side = math.Copysign(1, s.yawErr)
	s.seen, s.seenAt = true, at
}

// Tick decides the next move.
func (s *Seeker) Tick(now time.Time) Decision {
	if s.started.IsZero() {
		s.started = now
	}
	dt := 0.0
	if !s.last.IsZero() {
		dt = now.Sub(s.last).Seconds()
	}
	s.last = now
	st := Status{Seen: s.seen, X: s.mx, Y: s.my}
	if s.arrived {
		return Decision{Done: true, Status: st}
	}
	since := s.started
	if s.seen {
		since = s.seenAt
	}
	unseen := now.Sub(since)
	st.UnseenS = unseen.Seconds()
	if unseen > time.Duration(s.p.LostMS)*time.Millisecond {
		return Decision{Done: true, Err: fmt.Errorf("%w for %.1f s", ErrLost, unseen.Seconds()), Status: st}
	}
	var yawE, pitchE float64
	coasting := s.seen && unseen <= time.Duration(s.p.CoastMS)*time.Millisecond
	if coasting {
		yawE = s.yawErr
		if s.p.Pitch {
			pitchE = s.pitchErr
		}
		st.YawErr, st.PitchErr = yawE, pitchE
	}
	var yaw, pitch float64
	switch {
	case coasting:
		s.wYaw = turn.Rate(s.wYaw, yawE, dt, s.p.Turn)
		s.wPi = turn.Rate(s.wPi, pitchE, dt, s.p.Turn)
		yaw, pitch = s.wYaw*dt, s.wPi*dt
	default:
		// look around for it, level, without moving on
		st.Searching = true
		if s.side == 0 {
			s.side = 1
		}
		s.wYaw, s.wPi = s.side*s.p.SearchDegS, 0
		yaw = s.wYaw * dt
	}
	s.yawErr -= yaw
	s.pitchErr -= pitch
	s.sent = append(s.sent, sent{now, yaw, pitch})
	if len(s.sent) > 200 {
		s.sent = s.sent[len(s.sent)-200:]
	}
	d := Decision{DX: s.px.Of(yaw, s.p.YawPxPerDeg)}
	dy := s.py.Of(pitch, s.p.PitchPxPerDeg)
	if !s.p.InvertPitch {
		dy = -dy // looking up is a move up the screen
	}
	d.DY = dy
	d.Forward = coasting && math.Abs(yawE) < s.p.FaceDeg && math.Abs(pitchE) < s.p.FaceDeg
	st.Moving = d.Forward
	d.Status = st
	return d
}
