package combat

import (
	"errors"
	"math"
	"time"

	"github.com/portwatcher/aliceloop/pkg/turn"
)

// Params tune a fighter; zero fields take Defaults'.
type Params struct {
	// HFOVDeg is the camera's horizontal field of view: how far a marker
	// off the screen's centre is turned to face it.
	HFOVDeg float64
	// YawPxPerDeg is the mouse's gain (aliceloop calibrate).
	YawPxPerDeg float64
	// Turn shapes the camera's turn (pkg/turn); facing needs no more than a
	// few degrees, so its dead band is wider than following's.
	Turn turn.Params
	// Forward closes in on a target out of reach; Select picks the nearest
	// enemy (Tab).
	Forward, Select string
	// FaceDeg: closing in walks only while the target is this close to
	// straight ahead.
	FaceDeg float64
	// GapMS is the least time between two presses of any skill: a player's
	// fingers press three or four keys a second, not a key every frame.
	GapMS int
	// SelectEveryMS and MaxSelects bound Select presses; EndAfterMS ends the
	// fight once no enemy has been selected for that long and nothing hurts.
	SelectEveryMS, MaxSelects, EndAfterMS int
	// HurtMS: health that fell within this long means something is hitting
	// the character, even with no target selected.
	HurtMS int
	// WalkBlind walks in on a far target without its overhead bar on screen
	// (a boss that has none), on the camera's present heading.
	WalkBlind bool
	// StrafeLeft and StrafeRight circle the target while it is in reach and
	// faced, as a player keeps moving in a fight: one is held for StrafeMS
	// (0: never strafe), then the other, and the side changes at once when
	// a hit lands.
	StrafeLeft, StrafeRight string
	StrafeMS                int
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{HFOVDeg: 75, Turn: turn.Params{Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 3},
	Forward: "W", Select: "TAB", FaceDeg: 30, GapMS: 250, SelectEveryMS: 1500, MaxSelects: 30, EndAfterMS: 4000, HurtMS: 3000}

func (p Params) withDefaults() Params {
	d := Defaults
	set := func(v *float64, def float64) {
		if *v == 0 {
			*v = def
		}
	}
	seti := func(v *int, def int) {
		if *v == 0 {
			*v = def
		}
	}
	set(&p.HFOVDeg, d.HFOVDeg)
	if p.Turn == (turn.Params{}) {
		p.Turn = d.Turn
	}
	if p.Forward == "" {
		p.Forward = d.Forward
	}
	if p.Select == "" {
		p.Select = d.Select
	}
	set(&p.FaceDeg, d.FaceDeg)
	seti(&p.GapMS, d.GapMS)
	seti(&p.SelectEveryMS, d.SelectEveryMS)
	seti(&p.MaxSelects, d.MaxSelects)
	seti(&p.EndAfterMS, d.EndAfterMS)
	seti(&p.HurtMS, d.HurtMS)
	return p
}

// Checks are the slower readings of a frame, by the recipe's own nodes
// (OCR of the target's distance, a dialogue opening).
type Checks struct {
	// Far: the target is out of reach; Unwanted: it is not one to fight (no
	// quest enemy, too far to chase); Exit: the fight is over for the
	// recipe (a dialogue, a cut-scene).
	Far, Unwanted, Exit bool
	// Target, when TargetRead, says the target is selected in place of the
	// name's colour (a boss whose name is not an enemy's colour).
	Target, TargetRead bool
}

// Status is the fighter's state at a tick, for the log.
type Status struct {
	Target      bool    `json:"target"`
	Marker      bool    `json:"marker"`
	AimDeg      float64 `json:"aim_deg"`
	HP          float64 `json:"hp"`
	UnderAttack bool    `json:"under_attack,omitempty"`
	Far         bool    `json:"far,omitempty"`
	Closing     bool    `json:"closing,omitempty"`
	Strafe      string  `json:"strafe,omitempty"`
	Pressed     string  `json:"pressed,omitempty"`
	Selects     int     `json:"selects"`
	IdleS       float64 `json:"idle_s"`
	Done        bool    `json:"done,omitempty"`
}

// Decision is what to do at a tick.
type Decision struct {
	DX      int
	Forward bool
	// Strafe is the side key to hold now ("" none).
	Strafe string
	// Press is a key to tap now, held HoldMS.
	Press  string
	HoldMS int
	Done   bool
	Err    error
	Status Status
}

// ErrSelects ends a fight that kept selecting without finding an enemy.
var ErrSelects = errors.New("combat: no enemy to fight after every selection")

type command struct {
	at  time.Time
	yaw float64
}

// Fighter decides a fight; feed it frames with OnFrame and act on Tick.
type Fighter struct {
	s Spec
	p Params

	start, lastTick time.Time
	f               Features
	c               Checks
	frameAt         time.Time
	aim             float64 // degrees to the marker at frameAt
	cmds            []command
	w               float64 // turn rate
	px              turn.Pixels

	prevHP                float64
	lastHurt, lastTarget  time.Time
	lastPress, lastSelect time.Time
	pressed               map[string]time.Time
	selects               int
	side                  int // 0 left, 1 right
	sideAt                time.Time
}

// New is a fighter for the spec.
func New(s Spec, p Params) (*Fighter, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	p = p.withDefaults()
	if p.YawPxPerDeg <= 0 {
		return nil, errors.New("combat: calibrate the mouse's yaw gain first")
	}
	return &Fighter{s: s, p: p, pressed: map[string]time.Time{}}, nil
}

// OnFrame takes a frame captured at captured, measured, with its checks.
func (f *Fighter) OnFrame(ft Features, c Checks, captured time.Time) {
	if f.start.IsZero() {
		f.start = captured
	}
	f.f, f.c, f.frameAt = ft, c, captured
	if ft.Marker {
		focal := float64(ft.Width) / 2 / math.Tan(f.p.HFOVDeg*math.Pi/360)
		f.aim = math.Atan((ft.MarkerX-float64(ft.Width)/2)/focal) * 180 / math.Pi
		kept := f.cmds[:0]
		for _, c := range f.cmds {
			if c.at.After(captured) {
				kept = append(kept, c)
			}
		}
		f.cmds = kept
	}
	if f.selected() {
		f.lastTarget = captured
	}
	if ft.HP > 0 && f.prevHP > 0 && ft.HP < f.prevHP-0.005 {
		f.lastHurt = captured
	}
	if ft.HP > 0 {
		f.prevHP = ft.HP
	}
}

// Tick decides at now.
func (f *Fighter) Tick(now time.Time) Decision {
	p := f.p
	if f.start.IsZero() {
		f.lastTick = now
		return Decision{}
	}
	dt := math.Min(0.2, now.Sub(f.lastTick).Seconds())
	f.lastTick = now
	age := now.Sub(f.frameAt)
	target := f.selected() && age < 1500*time.Millisecond
	idleFrom := f.lastTarget
	if idleFrom.IsZero() {
		idleFrom = f.start
	}
	st := Status{Target: target, Marker: f.f.Marker, HP: f.f.HP, Selects: f.selects,
		UnderAttack: !f.lastHurt.IsZero() && now.Sub(f.lastHurt) < ms(p.HurtMS), Far: f.c.Far && target}
	if !target {
		st.IdleS = now.Sub(idleFrom).Seconds()
	}
	d := Decision{}
	if f.c.Exit {
		st.Done = true
		return Decision{Done: true, Status: st}
	}

	// face the target: the marker's bearing at its frame, less what the
	// mouse turned since
	facing := false
	if target && f.f.Marker && age < time.Second {
		err := f.aim
		for _, c := range f.cmds {
			err -= c.yaw
		}
		st.AimDeg = err
		f.w = turn.Rate(f.w, err, dt, p.Turn)
		if dx := f.px.Of(f.w*dt, p.YawPxPerDeg); dx != 0 {
			d.DX = dx
			f.cmds = append(f.cmds, command{at: now, yaw: float64(dx) / p.YawPxPerDeg})
		}
		facing = math.Abs(err) <= p.FaceDeg
	} else {
		f.w = 0
	}

	// close in on a target out of reach, facing it
	if !f.f.Marker && p.WalkBlind {
		facing = true
	}
	d.Forward = target && st.Far && facing
	st.Closing = d.Forward
	if p.StrafeMS > 0 && target && !st.Far && facing {
		hitSince := !f.lastHurt.IsZero() && f.lastHurt.After(f.sideAt.Add(300*time.Millisecond))
		if f.sideAt.IsZero() || now.Sub(f.sideAt) >= ms(p.StrafeMS) || hitSince {
			if !f.sideAt.IsZero() {
				f.side = 1 - f.side
			}
			f.sideAt = now
		}
		d.Strafe = []string{p.StrafeLeft, p.StrafeRight}[f.side]
	} else {
		f.sideAt = time.Time{}
	}
	st.Strafe = d.Strafe

	// staying alive comes first: a potion or a heal needs no target
	f.useSkill(now, false, &d, true)
	switch {
	case d.Press != "":
	case !target:
		if st.UnderAttack || st.IdleS < float64(p.EndAfterMS)/1000 && f.selects == 0 {
			f.selectIfDue(now, &d)
		}
		if f.selects >= p.MaxSelects && !st.UnderAttack && st.IdleS >= float64(p.EndAfterMS)/1000 {
			d.Done, d.Err = true, ErrSelects
		} else if st.IdleS >= float64(p.EndAfterMS)/1000 && !st.UnderAttack {
			d.Done = true
		}
	case f.c.Unwanted && !st.UnderAttack:
		f.selectIfDue(now, &d)
	}
	if d.Press == "" && !d.Done {
		f.useSkill(now, target && !st.Far, &d, false)
	}
	st.Pressed, st.Selects, st.Done = d.Press, f.selects, d.Done
	d.Status = st
	return d
}

// selected says the last frame had a target selected.
func (f *Fighter) selected() bool {
	if f.c.TargetRead {
		return f.c.Target
	}
	return f.f.Target
}

func (f *Fighter) selectIfDue(now time.Time, d *Decision) {
	if f.selects >= f.p.MaxSelects || now.Sub(f.lastSelect) < ms(f.p.SelectEveryMS) || now.Sub(f.lastPress) < ms(f.p.GapMS) {
		return
	}
	f.selects++
	f.lastSelect, f.lastPress = now, now
	d.Press, d.HoldMS = f.p.Select, 60
}

// useSkill presses the first skill that may be used now; survive limits
// it to the ones for low health.
func (f *Fighter) useSkill(now time.Time, inReach bool, d *Decision, survive bool) {
	if now.Sub(f.lastPress) < ms(f.p.GapMS) {
		return
	}
	hp := f.f.HP
	for i, k := range f.s.Skills {
		if i >= len(f.f.Ready) || !f.f.Ready[i] {
			continue
		}
		if t, ok := f.pressed[k.Name]; ok && now.Sub(t) < ms(k.interval()) {
			continue
		}
		if k.HPBelow > 0 && (hp <= 0 || hp >= k.HPBelow) || survive && k.HPBelow == 0 {
			continue
		}
		if !k.NoTarget && !inReach {
			continue
		}
		if k.After != "" {
			t, ok := f.pressed[k.After]
			if !ok || now.Sub(t) > ms(k.WithinMS) {
				continue
			}
		}
		f.pressed[k.Name], f.lastPress = now, now
		d.Press, d.HoldMS = k.Key, k.hold()
		return
	}
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }
