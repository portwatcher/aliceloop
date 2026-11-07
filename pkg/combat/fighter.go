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
	// Forward closes in on a target out of reach; Back steps away from one
	// too close (the recipe's close node, a ranged class); Select picks the
	// nearest enemy (Tab); Jump hops an obstacle a walk does not pass.
	Forward, Back, Select, Jump string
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
	// Evade rolls aside (with a side key held) when danger shows, a recipe
	// node or a danger zone of the spec, or right after a heavy hit (health
	// down by HeavyHit within a second); at most once every EvadeEveryMS.
	// Empty never evades.
	Evade        string
	EvadeEveryMS int
	HeavyHit     float64
	// ApproachMS: a walk in that has not reached the target in this long
	// jumps (an obstacle); twice as long selects another enemy, unless the
	// target is walked at blind (a boss, there is no other).
	ApproachMS int
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{HFOVDeg: 75, Turn: turn.Params{Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 3},
	Forward: "W", Back: "S", Select: "TAB", Jump: "SPACE", FaceDeg: 30, GapMS: 250, SelectEveryMS: 1500, MaxSelects: 30,
	EndAfterMS: 4000, HurtMS: 3000, EvadeEveryMS: 3000, HeavyHit: 0.15, ApproachMS: 8000}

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
	sets := func(v *string, def string) {
		if *v == "" {
			*v = def
		}
	}
	set(&p.HFOVDeg, d.HFOVDeg)
	if p.Turn == (turn.Params{}) {
		p.Turn = d.Turn
	}
	sets(&p.Forward, d.Forward)
	sets(&p.Back, d.Back)
	sets(&p.Select, d.Select)
	sets(&p.Jump, d.Jump)
	set(&p.FaceDeg, d.FaceDeg)
	seti(&p.GapMS, d.GapMS)
	seti(&p.SelectEveryMS, d.SelectEveryMS)
	seti(&p.MaxSelects, d.MaxSelects)
	seti(&p.EndAfterMS, d.EndAfterMS)
	seti(&p.HurtMS, d.HurtMS)
	seti(&p.EvadeEveryMS, d.EvadeEveryMS)
	set(&p.HeavyHit, d.HeavyHit)
	seti(&p.ApproachMS, d.ApproachMS)
	return p
}

// Checks are the slower readings of a frame, by the recipe's own nodes
// (OCR of the target's distance, a dialogue opening).
type Checks struct {
	// Far: the target is out of reach; Close: nearer than the fighter wants
	// it (a ranged class); Unwanted: it is not one to fight (no quest enemy,
	// too far to chase); Danger: an attack is coming (a cast bar's name, a
	// warning); Exit: the fight is over for the recipe (a dialogue).
	Far, Close, Unwanted, Danger, Exit bool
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
	Backing     bool    `json:"backing,omitempty"`
	Strafe      string  `json:"strafe,omitempty"`
	Evading     string  `json:"evading,omitempty"` // why: danger, zone, heavy hit
	Stuck       bool    `json:"stuck,omitempty"`
	Pressed     string  `json:"pressed,omitempty"`
	Selects     int     `json:"selects"`
	IdleS       float64 `json:"idle_s"`
	Done        bool    `json:"done,omitempty"`
}

// Decision is what to do at a tick.
type Decision struct {
	DX int
	// Forward, Back and Strafe are the movement keys to hold now.
	Forward, Back bool
	Strafe        string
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

type hpAt struct {
	at time.Time
	hp float64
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

	hps                          []hpAt // the last second's health
	prevHP                       float64
	lastHurt, lastTarget, heavy  time.Time
	lastPress, lastSelect, evade time.Time
	pressed                      map[string]time.Time
	slots                        []slotState
	selects                      int
	side                         int // 0 left, 1 right
	sideAt, closingFrom, farFrom time.Time
	jumpAt                       time.Time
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
	return &Fighter{s: s, p: p, pressed: map[string]time.Time{}, slots: make([]slotState, len(s.Skills))}, nil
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
	f.watchHealth(ft.HP, captured)
	f.watchSlots(ft, captured)
}

// watchHealth notes hits and heavy hits (HeavyHit lost within a second).
func (f *Fighter) watchHealth(hp float64, at time.Time) {
	if hp <= 0 { // a cut-scene, an effect over the bar: no reading
		return
	}
	if f.prevHP > 0 && hp < f.prevHP-0.005 {
		f.lastHurt = at
	}
	f.prevHP = hp
	kept := f.hps[:0]
	top := hp
	for _, h := range f.hps {
		if at.Sub(h.at) <= time.Second {
			kept = append(kept, h)
			top = math.Max(top, h.hp)
		}
	}
	f.hps = append(kept, hpAt{at, hp})
	if top-hp >= f.p.HeavyHit {
		f.heavy = at
		f.hps = f.hps[:0] // one heavy hit, one evade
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
	facing := f.face(now, dt, target, age, &d, &st)
	f.move(now, target, facing, &d, &st)
	if f.dodge(now, &d, &st) {
		d.Status = st
		return d
	}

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
	case st.UnderAttack && st.Far && !p.WalkBlind && !f.farFrom.IsZero() && now.Sub(f.farFrom) > 2*time.Second:
		// hit while the target is far: something else is hitting; the
		// nearest enemy (Tab) is that one
		f.selectIfDue(now, &d)
	case st.Stuck:
		f.unstick(now, &d)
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
	f.closingFrom = time.Time{}
	d.Press, d.HoldMS = f.p.Select, 60
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }
