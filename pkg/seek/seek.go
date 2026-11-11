// Package seek steers toward a marker the game draws on the live screen,
// a quest diamond the character flies or walks at, the way a player does:
// the view turns smoothly until the marker sits ahead (pkg/turn) and the
// forward key stays down while it does. Frames give the marker's
// candidates (a recipe node's boxes); the seeker tracks one of them in
// angle space, carried along by its own mouse moves, holds its course
// through a few frames without it (a flash, a wing in front) and searches
// by turning when it stays away. The leg ends when frames say the
// character has arrived, and fails when the marker stays away or stops
// coming nearer while the character moves at it.
package seek

import (
	"errors"
	"fmt"
	"image"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// Params tune a seeker; zero fields take Defaults'.
type Params struct {
	// HFOVDeg is the camera's horizontal field of view: how far a marker
	// off the screen's centre is turned to face it.
	HFOVDeg float64
	// YawPxPerDeg and PitchPxPerDeg are the mouse's gains (aliceloop
	// calibrate); InvertPitch flips the vertical axis. Pitch needs its own
	// measured gain.
	YawPxPerDeg, PitchPxPerDeg float64
	InvertPitch                bool
	// Pitch aims the view's pitch at the marker too: flying or swimming,
	// the character moves where the camera looks. Off, only the yaw turns.
	Pitch bool
	// AimY is where the marker is held, as a share of the frame's height
	// from the top (default 0.5): the camera looks over the character, so a
	// marker held a little above the centre is not behind it.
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
	// MaxJump is how far, as a share of the field of view, the tracked
	// marker may be from where the seeker's own turns carried it and still
	// be the same one (default 0.2). A candidate farther away is another
	// marker or a false one: it is taken only once the tracked one has
	// been away for CoastMS and it has held still, in angle space, for
	// ConfirmFrames frames in a row (default 3). The first marker is
	// confirmed the same way.
	MaxJump       float64
	ConfirmFrames int
	// ArriveFrames: the leg ends once this many frames in a row say the
	// character has arrived (default 2): one misread is no arrival.
	ArriveFrames int
	// StallMS fails the leg once forward has been held this long while the
	// marker neither grew nor changed its direction (0: never): something
	// the character cannot pass stands between it and the marker.
	StallMS int
	Turn    turn.Params
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{HFOVDeg: 75, AimY: 0.5, FaceDeg: 15, CoastMS: 1500, LostMS: 15000, SearchDegS: 45, MaxJump: 0.2,
	ConfirmFrames: 3, ArriveFrames: 2, Turn: turn.Params{Response: 3, MaxRateDeg: 180, MaxAccelDeg: 540, DeadbandDeg: 1}}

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
	for _, f := range []struct {
		v   *int
		def int
	}{{&p.CoastMS, d.CoastMS}, {&p.LostMS, d.LostMS}, {&p.ConfirmFrames, d.ConfirmFrames}, {&p.ArriveFrames, d.ArriveFrames}} {
		if *f.v == 0 {
			*f.v = f.def
		}
	}
	if p.Turn == (turn.Params{}) {
		p.Turn = d.Turn
	}
	return p
}

// Validate checks the parameters. A zero field means its default, so the
// ranges below are those of a field that is set.
func (p Params) Validate() error {
	p = p.withDefaults()
	bad := func(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }
	switch {
	case bad(p.HFOVDeg) || bad(p.AimY) || bad(p.FaceDeg) || bad(p.SearchDegS) || bad(p.MaxJump) || bad(p.YawPxPerDeg) || bad(p.PitchPxPerDeg):
		return errors.New("seek parameters must be finite numbers")
	case !(p.YawPxPerDeg > 0):
		return errors.New("seek needs the mouse's measured yaw pixels per degree: give yaw_px_per_degree, or save a calibration profile for the game (aliceloop calibrate MAP ... --save GAME)")
	case p.Pitch && !(p.PitchPxPerDeg > 0):
		return errors.New("seek aiming the pitch (camera3d) needs the mouse's measured pitch pixels per degree (aliceloop calibrate)")
	case p.PitchPxPerDeg < 0:
		return errors.New("seek pitch pixels per degree must be positive")
	case p.HFOVDeg < 20 || p.HFOVDeg > 150:
		return errors.New("seek hfov must be 20–150 degrees (0: the default 75)")
	case p.AimY <= 0 || p.AimY >= 1:
		return errors.New("seek aim_y must be inside the frame, above 0 and below 1 (0: the default 0.5)")
	case p.MaxJump <= 0 || p.MaxJump > 1:
		return errors.New("seek max_jump must be above 0 and at most 1 (0: the default 0.2)")
	case p.FaceDeg <= 0 || p.FaceDeg > 90:
		return errors.New("seek face_deg must be above 0 and at most 90 (0: the default 15)")
	case p.SearchDegS <= 0 || p.SearchDegS > 360:
		return errors.New("seek search_deg_s must be above 0 and at most 360 (0: the default 45)")
	case p.CoastMS < 0 || p.LostMS < p.CoastMS:
		return errors.New("seek needs coast_ms at most lost_ms, neither negative (0: the defaults 1500 and 15000)")
	case p.ConfirmFrames < 1 || p.ConfirmFrames > 20 || p.ArriveFrames < 1 || p.ArriveFrames > 20:
		return errors.New("seek confirm and arrive frames must be 1–20 (0: the defaults 3 and 2)")
	case p.StallMS < 0:
		return errors.New("seek stall time must not be negative (0: never)")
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
	// Waiting: no frame since the start or since the game came back in
	// front; nothing is sent until one comes.
	Waiting bool `json:"waiting,omitempty"`
	// Pending counts candidates being confirmed; Arriving the frames in a
	// row that said arrived.
	Pending  int     `json:"pending,omitempty"`
	Arriving int     `json:"arriving,omitempty"`
	UnseenS  float64 `json:"unseen_s,omitempty"`
	StallS   float64 `json:"stall_s,omitempty"` // forward held without the marker coming nearer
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

// ErrLost ends a leg whose marker stayed away for LostMS; ErrStalled one
// whose marker did not come nearer while forward was held for StallMS.
var (
	ErrLost    = errors.New("seek: the marker is not on screen")
	ErrStalled = errors.New("seek: the marker does not come nearer")
)

// Seeker turns toward the marker it tracks; feed it frames with OnFrame
// and act on Tick. Interrupted and Resumed bracket a time the game took no
// input (not in front).
type Seeker struct {
	p Params

	started time.Time
	// the tracked marker: its error now (at the frame less the turns sent
	// since) and where it was on the frame; lostFrom is the frame it was
	// last seen on (the start before it was)
	seen, everSeen   bool
	lostFrom         time.Time
	yawErr, pitchErr float64
	mx, my           float64
	side             float64 // the side the marker was last seen on: 1 right, -1 left
	pending          []cand  // candidates not yet confirmed, carried by the turns like the track
	arrivals         int
	arrived          bool
	waiting          bool // no frame since the start or the last resume

	wYaw, wPi              float64 // turn rates, degrees a second
	px, py                 turn.Pixels
	last                   time.Time
	sent                   []sent  // turns sent, to take out of a frame captured before them
	turnedYaw, turnedPitch float64 // every turn sent: the camera's heading from where it started

	awayAt, resumedAt time.Time
	prog              progress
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
	return &Seeker{p: p.withDefaults(), waiting: true}, nil
}

// Looked says a frame has come and it did not say the character arrived:
// the leg has something to steer by.
func (s *Seeker) Looked() bool { return !s.waiting && s.arrivals == 0 }

// Tick decides the next move.
func (s *Seeker) Tick(now time.Time) Decision {
	p := s.p
	if s.started.IsZero() {
		s.started = now
		if s.lostFrom.IsZero() {
			s.lostFrom = now
		}
	}
	dt := 0.0
	if !s.last.IsZero() {
		dt = math.Max(0, now.Sub(s.last).Seconds())
	}
	s.last = now
	s.dropStale(now)
	coasting := s.seen && now.Sub(s.lostFrom) <= ms(p.CoastMS)
	if !coasting && s.adopt() {
		coasting = now.Sub(s.lostFrom) <= ms(p.CoastMS)
	}
	unseen := now.Sub(s.lostFrom)
	st := Status{Seen: coasting, X: s.mx, Y: s.my, Pending: len(s.pending), Arriving: s.arrivals, Waiting: s.waiting,
		StallS: s.prog.held}
	switch {
	case s.arrived:
		return Decision{Done: true, Status: st}
	case unseen > ms(p.LostMS):
		st.UnseenS = unseen.Seconds()
		return Decision{Done: true, Err: fmt.Errorf("%w for %.1f s", ErrLost, unseen.Seconds()), Status: st}
	case p.StallMS > 0 && s.prog.held*1000 >= float64(p.StallMS):
		return Decision{Done: true, Err: fmt.Errorf("%w: forward held %.1f s while it neither grew nor moved", ErrStalled, s.prog.held), Status: st}
	case s.waiting:
		s.wYaw, s.wPi = 0, 0
		return Decision{Status: st}
	}
	if !coasting {
		st.UnseenS = unseen.Seconds()
	}
	var yaw, pitch float64
	switch {
	case coasting:
		pitchE := 0.0
		if p.Pitch {
			pitchE = s.pitchErr
		}
		st.YawErr, st.PitchErr = s.yawErr, pitchE
		s.wYaw, yaw = turn.Step(s.wYaw, s.yawErr, dt, p.Turn)
		s.wPi, pitch = turn.Step(s.wPi, pitchE, dt, p.Turn)
	case len(s.pending) > 0:
		// a candidate on screen: look at it until it is confirmed or gone
		s.wYaw, s.wPi = 0, 0
	default:
		// look around for it, turning toward the side it went, at the
		// height it was last seen (where it most likely still is)
		st.Searching = true
		if s.side == 0 {
			s.side = 1
		}
		dtc := math.Min(dt, turn.MaxTickS)
		s.wYaw += turn.Clamp(s.side*p.SearchDegS-s.wYaw, p.Turn.MaxAccelDeg*dtc)
		yaw = s.wYaw * dtc
		if p.Pitch && s.everSeen {
			s.wPi, pitch = turn.Step(s.wPi, s.pitchErr, dt, p.Turn)
		} else {
			s.wPi = 0
		}
	}
	s.turned(now, yaw, pitch)
	d := Decision{DX: s.px.Of(yaw, p.YawPxPerDeg)}
	if p.Pitch {
		d.DY = s.py.Of(pitch, p.PitchPxPerDeg)
		if !p.InvertPitch {
			d.DY = -d.DY // looking up is a move up the screen
		}
	}
	d.Forward = coasting && math.Abs(st.YawErr) < p.FaceDeg && math.Abs(st.PitchErr) < p.FaceDeg
	if d.Forward {
		s.prog.held += math.Min(dt, 0.5)
	}
	st.Moving, st.StallS = d.Forward, s.prog.held
	d.Status = st
	return d
}

// turned books a turn sent at now: the track and the candidates move the
// other way, and a frame captured before now still shows them where they
// were.
func (s *Seeker) turned(now time.Time, yaw, pitch float64) {
	s.yawErr -= yaw
	s.pitchErr -= pitch
	for i := range s.pending {
		s.pending[i].ey -= yaw
		s.pending[i].ep -= pitch
	}
	s.turnedYaw += yaw
	s.turnedPitch += pitch
	s.sent = append(s.sent, sent{now, yaw, pitch})
	if len(s.sent) > 400 {
		s.sent = s.sent[len(s.sent)-400:]
	}
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }
