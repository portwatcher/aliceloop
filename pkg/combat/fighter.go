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
	// PitchPxPerDeg is the mouse's vertical gain, positive when a positive
	// dy looks down (calib.Profile). LevelDeg levels the camera at the
	// fight's start: pushed down past the pitch's lower limit, then raised
	// this many degrees, a player's view ahead (55 on Aion 2, live test of
	// 2026-11-14); a camera left facing the sky saw no enemy and selected
	// none. LookDeg: with no target LookDeg after a Select, the camera turns
	// this far and selects again, up to a whole turn. CamDegPerS is how
	// fast both turn. Zero LevelDeg or LookDeg does neither.
	PitchPxPerDeg, LevelDeg, LookDeg, CamDegPerS float64
	// CameraLagMS is how long a turn takes to show in a captured frame (the
	// game smooths the mouse, a capture shows a frame already rendered):
	// turns sent within it before a frame are still owed after it. With
	// none, every turn counted at once and the camera stopped short of
	// its target frame after frame (live, 2026-11-14).
	CameraLagMS int
	// AimY holds the target's marker at this share of the screen's height
	// with the camera's pitch, as the yaw holds it at the centre (0: the
	// pitch is left alone). Walking in on a target slid its marker off the
	// bottom of a camera aimed by yaw alone, and the fight lost it (live,
	// 2026-11-14).
	AimY float64
	// WaitHitMS makes the fight a defence: nothing is pressed until the
	// character's health falls, and with no hit within this long after
	// the first frame the fight ends at once, successfully. 0 fights at
	// once.
	WaitHitMS int
}

// Defaults are the parameters a zero field takes.
var Defaults = Params{HFOVDeg: 75, Turn: turn.Params{Response: 4, MaxRateDeg: 240, MaxAccelDeg: 720, DeadbandDeg: 3},
	Forward: "W", Back: "S", Select: "TAB", Jump: "SPACE", FaceDeg: 30, GapMS: 250, SelectEveryMS: 1500, MaxSelects: 30,
	EndAfterMS: 4000, HurtMS: 3000, EvadeEveryMS: 3000, HeavyHit: 0.15, ApproachMS: 8000, CamDegPerS: 120}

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
	set(&p.CamDegPerS, d.CamDegPerS)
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
	// Forbidden: the target must not be attacked even when something hits
	// the character (a trap, an object being searched). Hit: the recipe
	// saw the character hit lately (its state), which counts as a hit the
	// fight saw itself.
	Forbidden, Hit bool
	// Target, when TargetRead, says the target is selected in place of the
	// name's colour (a boss whose name is not an enemy's colour).
	Target, TargetRead bool
}

// Status is the fighter's state at a tick, for the log.
type Status struct {
	Target      bool    `json:"target"`
	Unwanted    bool    `json:"unwanted,omitempty"`  // the target is not one to fight, and it does not hit
	Forbidden   bool    `json:"forbidden,omitempty"` // the target is never one to fight
	Waiting     bool    `json:"waiting,omitempty"`   // a defence waiting for a hit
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
	// Unconfirmed names the skills whose icon no press has darkened: a
	// wrong key or slot box, or no cooldown; they are only tried now and
	// then.
	Unconfirmed []string `json:"unconfirmed,omitempty"`
}

// Decision is what to do at a tick.
type Decision struct {
	DX, DY int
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

// ErrSelects ends a fight that kept selecting without finding an enemy;
// ErrNoFight one that ended with nothing ever to fight: no enemy it wanted
// was selected and nothing hit the character (the name's box or colour,
// or the recipe's unwanted node, disagrees with the recipe's own start).
var (
	ErrSelects = errors.New("combat: no enemy to fight after every selection")
	ErrNoFight = errors.New("combat: no enemy to fight was selected and nothing hit the character")
)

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
	fresh           bool    // the last frame is recent enough to press keys on
	aim             float64 // degrees to the marker at frameAt
	markAt          time.Time
	cmds            []command
	w               float64 // turn rate
	px              turn.Pixels
	// the camera's own script (camera.go): the level's push and raise
	// left, the look's turn left and done, a Select owed after a look
	pitch                turn.Pixels
	levelPush, levelRise float64
	lookLeft, looked     float64
	leveled, afterLook   bool
	// the selected target's marker last seen, the last look's end, and how
	// far the camera has turned looking for the marker since
	markSeen, lookEnd time.Time
	sought            float64
	// the pitch's aim: degrees below where the marker should be at
	// markAt, the pitch turns since and the pitch's turn rate
	aimY  float64
	pcmds []command
	wy    float64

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
		return nil, errors.New("combat: no yaw gain: give yaw_px_per_degree, or save a calibration profile for the game (aliceloop calibrate MAP ... --save GAME)")
	}
	return &Fighter{s: s, p: p, pressed: map[string]time.Time{}, slots: make([]slotState, len(s.Skills))}, nil
}

// OnFrame takes a frame captured at captured, measured, with its checks.
func (f *Fighter) OnFrame(ft Features, c Checks, captured time.Time) {
	if f.start.IsZero() {
		f.start = captured
	}
	f.pickMark(&ft, captured)
	if ft.Marker {
		f.markSeen, f.sought = captured, 0
	}
	f.f, f.c, f.frameAt = ft, c, captured
	f.watchHealth(ft.HP, captured)
	if c.Hit {
		f.lastHurt = captured
	}
	if f.selected() && !c.Forbidden && (!c.Unwanted || f.hurt(captured)) {
		f.lastTarget = captured
	}
	f.watchSlots(ft, captured)
}

// pickMark chooses the bar the camera faces when the frame shows several:
// the one nearest where the last one was, less what the mouse turned
// since; the one nearest the screen's centre when there was none lately
// or none is near it (Measure's choice).
func (f *Fighter) pickMark(ft *Features, captured time.Time) {
	if !ft.Marker {
		return
	}
	focal := float64(ft.Width) / 2 / math.Tan(f.p.HFOVDeg*math.Pi/360)
	deg := func(x float64) float64 { return math.Atan((x-float64(ft.Width)/2)/focal) * 180 / math.Pi }
	var turned float64
	kept := f.cmds[:0]
	shown := captured.Add(-ms(f.p.CameraLagMS))
	for _, c := range f.cmds {
		if c.at.After(shown) {
			kept = append(kept, c)
		} else {
			turned += c.yaw // since the last bar, which f.aim is
		}
	}
	if len(ft.Marks) > 1 && !f.markAt.IsZero() && captured.Sub(f.markAt) < time.Second {
		want, best, bd := f.aim-turned, -1, float64(markJumpDeg)
		for i, m := range ft.Marks {
			if d := math.Abs(deg(m.X) - want); d < bd {
				best, bd = i, d
			}
		}
		if best >= 0 {
			ft.MarkerX, ft.MarkerY = ft.Marks[best].X, ft.Marks[best].Y
		}
	}
	f.aim, f.markAt, f.cmds = deg(ft.MarkerX), captured, kept
	if f.p.AimY > 0 && ft.Height > 0 {
		f.aimY = math.Atan((ft.MarkerY-f.p.AimY*float64(ft.Height))/focal) * 180 / math.Pi
		pkept := f.pcmds[:0]
		for _, c := range f.pcmds {
			if c.at.After(shown) {
				pkept = append(pkept, c)
			}
		}
		f.pcmds = pkept
	}
}

// markJumpDeg is how far a bar may move between two frames, beyond the
// mouse's own turns, and still be the one faced.
const markJumpDeg = 12.0

// hurt says the health fell within HurtMS before at.
func (f *Fighter) hurt(at time.Time) bool {
	return !f.lastHurt.IsZero() && at.Sub(f.lastHurt) < ms(f.p.HurtMS)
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
	dt := math.Max(0, now.Sub(f.lastTick).Seconds())
	f.lastTick = now
	age := now.Sub(f.frameAt)
	// keys are pressed only on what a recent frame showed, whose exit
	// nodes were read: a click must not land on a dialogue (a death's
	// resurrection choices) that opened since
	f.fresh = age < freshFrame
	target := f.selected() && age < 1500*time.Millisecond
	idleFrom := f.lastTarget
	if idleFrom.IsZero() {
		idleFrom = f.start
	}
	st := Status{Target: target, Marker: f.f.Marker, HP: f.f.HP, Selects: f.selects,
		UnderAttack: f.hurt(now), Far: f.c.Far && target, Unconfirmed: f.unconfirmed()}
	// an unwanted target is fought only while something hits the
	// character; a forbidden one never
	st.Forbidden = target && f.c.Forbidden
	wanted := target && !f.c.Forbidden && (!f.c.Unwanted || st.UnderAttack)
	st.Unwanted = target && !wanted
	if !wanted {
		st.IdleS = now.Sub(idleFrom).Seconds()
	}
	if f.c.Exit {
		st.Done = true
		return Decision{Done: true, Status: st}
	}
	f.startLevel()
	if cam := (Decision{}); f.camera(now, dt, &cam) {
		cam.Status = st
		return cam
	}
	if p.WaitHitMS > 0 && f.lastHurt.IsZero() {
		// a defence: nothing until something hits the character
		st.Waiting = true
		if now.Sub(f.start) >= ms(p.WaitHitMS) {
			st.Done = true
			return Decision{Done: true, Status: st}
		}
		return Decision{Status: st}
	}
	d := Decision{}
	f.seekMark(now, target)
	facing := f.face(now, dt, target, age, &d, &st)
	f.move(now, wanted, facing, &d, &st)
	if f.dodge(now, &d, &st) {
		d.Status = st
		return d
	}

	// staying alive comes first: a potion or a heal needs no target
	f.useSkill(now, false, &d, true)
	idle := st.IdleS >= float64(p.EndAfterMS)/1000 && !st.UnderAttack
	switch {
	case d.Press != "":
	case !target:
		if searching := f.search(now, st, idle, &d); idle && !searching {
			f.end(&d)
		}
	case !wanted:
		// not one to fight: look for another, and hand the character back
		// when none turns up
		if idle {
			f.end(&d)
		} else {
			f.selectIfDue(now, &d)
		}
	case st.UnderAttack && st.Far && !p.WalkBlind && !f.farFrom.IsZero() && now.Sub(f.farFrom) > 2*time.Second:
		// hit while the target is far: something else is hitting; the
		// nearest enemy (Tab) is that one
		f.selectIfDue(now, &d)
	case st.Stuck:
		f.unstick(now, &d)
	}
	if d.Press == "" && !d.Done {
		// a skill only at a target in front: one selected but not on the
		// screen is looked for first (seekMark), not struck at the air
		// (live, 2026-11-14)
		f.useSkill(now, wanted && !st.Far && (facing || p.WalkBlind), &d, false)
	}
	st.Pressed, st.Selects, st.Done = d.Press, f.selects, d.Done
	d.Status = st
	return d
}

// freshFrame is the oldest frame keys are pressed on.
const freshFrame = 500 * time.Millisecond

// end ends a fight with nothing left to fight: an error when there never
// was anything (ErrSelects, ErrNoFight).
func (f *Fighter) end(d *Decision) {
	d.Done = true
	switch {
	case f.selects >= f.p.MaxSelects:
		d.Err = ErrSelects
	case f.lastTarget.IsZero() && f.lastHurt.IsZero():
		d.Err = ErrNoFight
	}
}

// selected says the last frame had a target selected.
func (f *Fighter) selected() bool {
	if f.c.TargetRead {
		return f.c.Target
	}
	return f.f.Target
}

func (f *Fighter) selectIfDue(now time.Time, d *Decision) {
	if !f.fresh || f.selects >= f.p.MaxSelects || now.Sub(f.lastSelect) < ms(f.p.SelectEveryMS) || now.Sub(f.lastPress) < ms(f.p.GapMS) {
		return
	}
	f.selects++
	f.lastSelect, f.lastPress = now, now
	f.closingFrom, f.markAt = time.Time{}, time.Time{} // another target, another bar
	d.Press, d.HoldMS = f.p.Select, 60
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }
