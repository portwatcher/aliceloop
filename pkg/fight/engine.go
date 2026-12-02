package fight

import (
	"slices"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
	"github.com/portwatcher/aliceloop/pkg/turn"
)

// The phases of a fight. One is chosen on every tick from the facts and
// what the fight remembers; only the chosen one decides the input.
const (
	PhaseFrozen   = "frozen"   // the HUD is gone: nothing is pressed
	PhaseBlind    = "blind"    // whether a target is selected is not read
	PhaseGuard    = "guard"    // a defence waiting for a hit
	PhaseEvade    = "evade"    // rolling aside
	PhaseAcquire  = "acquire"  // taking a target
	PhaseVerify   = "verify"   // waiting to read what the target is
	PhaseDrop     = "drop"     // letting go of a target not to fight
	PhasePrepare  = "prepare"  // the keys pressed once before the blows
	PhaseApproach = "approach" // getting into reach
	PhaseEngage   = "engage"   // attacking
	PhaseConfirm  = "confirm"  // the target is gone: was it killed?
	PhaseLoot     = "loot"     // taking what it dropped
	PhaseWatch    = "watch"    // no target and nothing in sight, not over yet
)

// How a fight ended.
const (
	// OutcomeKilled: at least one target went with evidence of its death.
	OutcomeKilled = "killed"
	// OutcomeUnverified: targets went, none with evidence.
	OutcomeUnverified = "unverified"
	// OutcomeNoFight: there was never a target to fight and nothing hit.
	OutcomeNoFight = "no_fight"
	// OutcomeExit: the recipe took the character back.
	OutcomeExit = "exit"
	// OutcomeFailed: the fight gave up; Result.Code says why.
	OutcomeFailed = "failed"
)

// Why a fight gave up, or what cut it short.
const (
	CodeNoTarget      = "no_target"
	CodeForbidden     = "forbidden"
	CodeUnwanted      = "unwanted"
	CodeTargetUnknown = "target_unknown"
	CodeUnreachable   = "unreachable"
	CodeNoDamage      = "no_damage"
	CodeTimeout       = "timeout"
)

// Tap is a key pressed for HoldMS.
type Tap struct {
	Key    string `json:"key"`
	HoldMS int    `json:"hold_ms"`
}

// Output is what to do at a tick. Hold lists the keys held now: a key held
// before and not listed is released, so a phase that stops asking for a
// key lets it go.
type Output struct {
	Hold   []string `json:"hold,omitempty"`
	Taps   []Tap    `json:"taps,omitempty"`
	DX, DY int
	Done   bool   `json:"done,omitempty"`
	Result Result `json:"-"`
	Trace  Trace  `json:"trace"`
}

func (o *Output) hold(key string) {
	if key != "" && !slices.Contains(o.Hold, key) {
		o.Hold = append(o.Hold, key)
	}
}

func (o *Output) letGo(key string) {
	o.Hold = slices.DeleteFunc(o.Hold, func(k string) bool { return k == key })
}

// Trace is the engine's state at a tick, for the log: the phase and the
// condition that chose it.
type Trace struct {
	Phase  string  `json:"phase"`
	Why    string  `json:"why"`
	AimDeg float64 `json:"aim_deg,omitempty"`
	Rounds int     `json:"rounds,omitempty"`
	Tries  int     `json:"tries,omitempty"`
}

// Result summarizes a fight.
type Result struct {
	Outcome    string                    `json:"outcome"`
	Code       string                    `json:"code,omitempty"`
	Kills      int                       `json:"kills"`
	Unverified int                       `json:"unverified"`
	Seconds    float64                   `json:"seconds"`
	Phases     map[string]float64        `json:"phases"`
	Keys       map[string]map[string]int `json:"keys,omitempty"`
}

// Fought says the fight did what a recipe sends it for: it killed, or
// lost its targets without knowing.
func (r Result) Fought() bool { return r.Outcome == OutcomeKilled || r.Outcome == OutcomeUnverified }

type command struct {
	at         time.Time
	yaw, pitch float64
}

// span is a stretch of time the character walked forward.
type span struct{ from, to time.Time }

type sample struct {
	at time.Duration
	v  float64
}

const never = time.Duration(-1 << 62)

// Engine decides one fight; call Tick with the facts every control period.
type Engine struct {
	p Profile

	started   bool
	start     time.Time
	last      time.Time
	t         time.Duration // the fight's own clock, which stands still while frozen
	phase     string
	why       string
	phaseFrom time.Duration
	phases    map[string]time.Duration

	// the target
	read       bool // whether one is selected was read on this tick
	changed    bool // the game said the target changed, on the last tick
	present    bool
	absentFrom time.Duration
	everTarget bool
	engaged    bool // the target is one the fight took on
	dropping   bool // the fight let the target go itself
	lastFight  time.Duration
	hp, hpMin  float64
	hpKnown    bool
	lostHPMin  float64
	lostHP     bool

	// hits landing, or not
	noDamageFrom time.Duration
	rounds       int
	closeUntil   time.Duration
	damageAt     time.Duration

	// the approach
	walking     bool // the forward key was held on the last tick
	walkFrom    time.Time
	walks       []span
	crept       bool    // this engagement already stepped in for its first hit
	distV       float64 // the last distance read, and its frame
	distAt      time.Time
	closing     float64 // how fast the readings fell while walking in, per second
	best        float64
	bestAt      time.Duration
	bestSet     bool
	seenAt      time.Duration
	bearingSeen time.Duration
	side        float64
	swept       float64
	rung        int
	aimDeg      float64
	run         sprinter // the approach's runs (sprint.go)
	pathing     bool     // the game walks to this target: the straight walk was blocked

	// the camera
	wYaw, wPitch   float64
	pitched        float64 // the pitch turned since the fight began, degrees down
	pxYaw, pxPitch turn.Pixels
	cmds           []command
	yawSent        float64 // every yaw the mouse was sent since the fight began
	track          tracker // the target's bearing and drift (track.go)

	// taking a target
	trying   bool
	tryFrom  time.Duration
	tries    int
	looked   float64
	lookLeft float64
	// dropLooked: how far the fight turned to look past targets not to
	// fight, a whole turn at most
	dropLooked float64
	// facing: turning at an enemy in view before the select key; since
	// when, and where the one chosen was on the last tick
	faceFrom  time.Duration
	faceYaw   float64
	facePitch float64 // and how far below the crosshair's line, when known
	faceLow   bool
	// picking (pick.go): the select key went with an enemy under the
	// crosshair, and the target it takes is checked to be that one
	aimedPick, checking, retab bool
	checkFrom                  time.Duration
	repicks                    int
	// missed: the select key took nothing with an enemy in view, which is
	// then walked at; closed: how long this search has walked so
	missed   bool
	closed   time.Duration
	sweepV   float64       // the look's rate now, degrees a second
	sweepAt  time.Duration // the fight's clock at the look's last tick
	gaveUp   bool
	dropAt   time.Duration
	drops    int
	dropCode string

	// after the target
	pendingConfirm, pendingLoot bool
	confirmFrom, lootFrom       time.Duration
	lootTap                     time.Duration
	kills, unverified           int

	// the character
	hitSeen bool
	hitAt   time.Duration
	selfHP  []sample

	// an evasion
	evading     bool
	evadeFrom   time.Duration
	evadeAt     time.Duration
	evadeTapped bool
	evadeLeft   bool

	keys          []keyState
	lastTap       time.Duration
	suppressUntil time.Duration
	prepared      bool
	toggledAt     time.Duration

	ending  bool
	done    bool
	outcome string
	code    string
	result  Result
}

// New is an engine for the profile.
func New(p Profile) (*Engine, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	p = p.withDefaults()
	e := &Engine{p: p, phases: map[string]time.Duration{}, absentFrom: never, hpMin: 1,
		noDamageFrom: never, closeUntil: never, damageAt: never, evadeAt: never, lastTap: never,
		suppressUntil: never, toggledAt: never, lootTap: never, dropAt: never, hitAt: never, sweepAt: never, faceFrom: never, side: 1}
	for _, k := range p.Keys {
		e.keys = append(e.keys, keyState{spec: k, lastTap: never})
	}
	return e, nil
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

// holds judges a role; one the game does not declare is def.
func (e *Engine) holds(f Facts, role string, def state.Tri) state.Tri {
	if !e.p.has(role) {
		return def
	}
	return f.Holds(role)
}

// number is a declared role's value while it is fresh.
func (e *Engine) number(now time.Time, f Facts, role string) (float64, bool) {
	if !e.p.has(role) {
		return 0, false
	}
	v, at, ok := f.Number(role)
	return v, ok && now.Sub(at) <= ms(e.p.Timing.FreshMS)
}

// maxTick is the longest tick counted: one that comes late does not spend
// the time missed at once.
const maxTick = 100 * time.Millisecond

// Tick decides at now.
func (e *Engine) Tick(now time.Time, f Facts) Output {
	if e.done {
		return Output{Done: true, Result: e.result}
	}
	var dt time.Duration
	if !e.started {
		e.started, e.start = true, now
	} else if dt = now.Sub(e.last); dt < 0 {
		dt = 0
	} else if dt > maxTick {
		dt = maxTick
	}
	e.last = now
	frozen := e.holds(f, RoleFrozen, state.False) == state.True
	if !frozen {
		e.t += dt
		e.phases[e.phase] += dt
	}
	out := Output{}
	switch {
	case e.holds(f, RoleExit, state.False) == state.True:
		e.end(OutcomeExit, "")
	case now.Sub(e.start) >= ms(e.p.TimeoutMS):
		// a fight that kept finding enemies until its limit fought: a farm
		// ended on 15 kills in 120 s counted as a failure (live, 2026-11-17)
		e.endBy(CodeTimeout)
	case frozen:
		e.setPhase(PhaseFrozen, "the HUD is gone")
	default:
		e.observe(now, f)
		phase, why := e.choose(now, f)
		if !e.ending {
			e.setPhase(phase, why)
			e.act(now, dt, f, &out)
			if e.phase != PhaseEvade && e.phase != PhaseGuard {
				e.anyKeys(f, &out)
			}
		}
	}
	if e.ending {
		return e.finish(now, &out)
	}
	out.Trace = Trace{Phase: e.phase, Why: e.why, AimDeg: e.aimDeg, Rounds: e.rounds, Tries: e.tries}
	return out
}

func (e *Engine) setPhase(phase, why string) {
	e.why = why
	if phase == e.phase {
		return
	}
	if phase == PhaseEngage {
		e.noDamageFrom, e.crept = e.t, false
	}
	if phase != PhaseApproach && phase != PhaseEngage && phase != PhaseAcquire {
		// the camera turns from rest when a phase takes it again
		e.wYaw, e.wPitch = 0, 0
	}
	e.phase, e.phaseFrom, e.rung = phase, e.t, -1
}

// end ends the fight after this tick's input.
func (e *Engine) end(outcome, code string) {
	e.ending, e.outcome, e.code = true, outcome, code
}

// endBy ends the fight for a reason that is a failure unless the fight
// already fought: then what it did stands, with the reason beside it.
func (e *Engine) endBy(code string) {
	if o := e.history(); o != OutcomeNoFight {
		e.end(o, code)
		return
	}
	e.end(OutcomeFailed, code)
}

// history is the outcome the kills so far give.
func (e *Engine) history() string {
	switch {
	case e.kills > 0:
		return OutcomeKilled
	case e.unverified > 0:
		return OutcomeUnverified
	}
	return OutcomeNoFight
}

func (e *Engine) finish(now time.Time, out *Output) Output {
	out.Hold = nil
	if e.p.Rotation.Kind == RotationToggle && e.toggledAt != never {
		out.Taps = append(out.Taps, Tap{Key: e.p.Rotation.Key, HoldMS: tapMS})
	}
	e.done = true
	e.result = Result{Outcome: e.outcome, Code: e.code, Kills: e.kills, Unverified: e.unverified,
		Seconds: now.Sub(e.start).Seconds(), Phases: map[string]float64{}, Keys: e.keyStats()}
	for name, d := range e.phases {
		if name != "" {
			e.result.Phases[name] = d.Seconds()
		}
	}
	out.Done, out.Result = true, e.result
	out.Trace = Trace{Phase: e.phase, Why: e.outcome + " " + e.code}
	return *out
}

// choose is the phase for this tick and the condition that picks it.
func (e *Engine) choose(now time.Time, f Facts) (string, string) {
	if e.evading {
		return PhaseEvade, "an evasion under way"
	}
	if why, due := e.evadeDue(f); due {
		e.evading, e.evadeFrom, e.evadeTapped = true, e.t, false
		return PhaseEvade, why
	}
	if e.p.Mode == ModeDefend && !e.hitSeen {
		if e.t >= ms(e.p.WaitHitMS) {
			e.end(OutcomeNoFight, "")
		}
		return PhaseGuard, "a defence: nothing hit the character yet"
	}
	if !e.read {
		// nothing is pressed on a screen that does not say what is selected
		if e.phase == PhaseBlind && e.t-e.phaseFrom > ms(e.p.Timing.VerifyMS) {
			e.endBy(CodeTargetUnknown)
		}
		return PhaseBlind, "whether a target is selected is not read"
	}
	if !e.present {
		return e.chooseAbsent(f)
	}
	if e.checking {
		if why, wait := e.checkPick(f); wait {
			return PhaseVerify, why
		}
	}
	forbidden := e.holds(f, RoleForbidden, state.False)
	wanted := e.holds(f, RoleWanted, state.True)
	fighting := e.engaged && (e.phase == PhaseApproach || e.phase == PhaseEngage)
	switch {
	case forbidden == state.True:
		e.dropCode = CodeForbidden
		return PhaseDrop, "the target is never one to fight"
	case forbidden == state.Unknown || wanted == state.Unknown:
		if fighting {
			return e.phase, "what the target is went unread; the fight goes on"
		}
		if e.phase == PhaseVerify && e.t-e.phaseFrom > ms(e.p.Timing.VerifyMS) {
			e.end(OutcomeFailed, CodeTargetUnknown)
		}
		return PhaseVerify, "what the target is is not read yet"
	case wanted == state.False && !e.hit() && !fighting:
		e.dropCode = CodeUnwanted
		return PhaseDrop, "the target is not one to fight and nothing hits"
	}
	e.engaged = true
	if !e.prepared {
		if e.prepareDue(f) {
			return PhasePrepare, "keys to press before the blows"
		}
		if e.phase != PhasePrepare || !e.keyPending(KeyPrepare) {
			e.prepared = true
		} else {
			return PhasePrepare, "waiting for the last key's effect"
		}
	}
	switch e.inReach(now, f) {
	case state.True:
		return PhaseEngage, "the target is in reach"
	case state.False:
		if e.phase == PhaseEngage && e.t-e.phaseFrom < ms(e.p.Timing.DwellMS) {
			return PhaseEngage, "out of reach a moment ago; staying a little"
		}
		return PhaseApproach, "the target is out of reach"
	}
	if fighting {
		return e.phase, "the distance went unread; the fight goes on"
	}
	return PhaseVerify, "the distance is not read yet"
}

// chooseAbsent is the phase with no target.
func (e *Engine) chooseAbsent(f Facts) (string, string) {
	if e.pendingConfirm {
		return PhaseConfirm, "the target is gone"
	}
	if e.pendingLoot && !e.hit() {
		return PhaseLoot, "a kill to loot"
	}
	if !e.everTarget {
		if e.gaveUp {
			e.end(OutcomeNoFight, CodeNoTarget)
		}
		return PhaseAcquire, "no target yet"
	}
	idle := e.t - e.lastFight
	if e.hit() || e.holds(f, RoleFoes, state.Unknown) == state.True {
		if e.gaveUp || idle > ms(e.p.Timing.LongMS) {
			e.end(e.history(), CodeNoTarget)
		}
		return PhaseAcquire, "an enemy is in sight or hits"
	}
	if idle > ms(e.p.Timing.ShortMS) {
		e.end(e.history(), "")
		return PhaseWatch, "nothing left to fight"
	}
	if !e.p.has(RoleFoes) && !e.gaveUp {
		return PhaseAcquire, "one look for another enemy"
	}
	return PhaseWatch, "nothing in sight; the fight stays open a moment"
}

// inReach: the attacks land from where the character stands. A distance
// read says so; without one, the target's health falling does, and a
// target whose distance stays unread is walked at until it does.
func (e *Engine) inReach(now time.Time, f Facts) state.Tri {
	if e.damageAt != never && e.t-e.damageAt <= 500*time.Millisecond {
		return state.True // the hits land
	}
	if d, ok := e.distance(now, f); ok {
		reach := e.p.Reach
		if e.phase == PhaseEngage {
			reach += 0.5
		}
		return tri(d <= reach)
	}
	if !e.p.has(RoleDistance) || e.t-e.seenAt > time.Second {
		return state.False
	}
	return state.Unknown
}

func tri(b bool) state.Tri {
	if b {
		return state.True
	}
	return state.False
}

// act runs the chosen phase.
func (e *Engine) act(now time.Time, dt time.Duration, f Facts, out *Output) {
	e.aimDeg = 0
	defer func() { e.walked(now, e.p.Move.Forward != "" && slices.Contains(out.Hold, e.p.Move.Forward)) }()
	switch e.phase {
	case PhaseEvade:
		e.evade(out)
	case PhaseAcquire:
		e.acquire(dt, f, out)
	case PhaseVerify:
		e.verify(out)
	case PhaseDrop:
		e.drop(dt, out)
	case PhasePrepare:
		e.pressFirst(KeyPrepare, f, out)
	case PhaseApproach:
		e.approach(now, dt, f, out)
	case PhaseEngage:
		e.engage(now, dt, f, out)
	case PhaseLoot:
		e.loot(f, out)
	}
}
