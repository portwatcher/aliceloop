package fight

import (
	"math"
	"slices"
	"sort"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// world is a small game for the engine to fight in with the loop closed:
// a character that walks where its camera looks, a camera that follows the
// mouse with a lag, enemies with a place and health, attacks that land
// only in reach and in front, and readings that come late and coarse as a
// screen's do. It knows nothing of any real game.
type world struct {
	now    time.Time
	x, y   float64
	yawSet float64 // where the mouse put the camera
	yaw    float64 // where the camera is, smoothed after it
	selfHP float64
	mobs   []*mob
	target *mob
	held   map[string]bool
	on     bool // the game's auto-battle (a rotation of kind toggle)

	// the game's rules
	speed, reach, dps, arc, lockRange float64
	autoLock, autoApproach            bool
	tabInView                         bool // Tab selects only an enemy on the screen
	tabAhead                          bool // Tab selects the enemy on the screen nearest its centre
	sight                             bool // the facts say where the enemies in view are (Sighted)
	// markLow is how far below the line the pitch holds it at the target's mark shows with the
	// camera as the fight found it, in degrees; pitched is how far down the mouse turned it since
	markLow, pitchPx, pitched float64
	smooth                    time.Duration
	blocked                   func(x, y float64) bool
	despawnAt                 float64 // a target at this health vanishes (it ran home)

	// the screen
	pxPerDeg, hfov                  float64
	frameEvery, frameLag, distEvery time.Duration
	lastFrame, lastDist             time.Time
	dist                            float64
	distAt                          time.Time
	distRead                        bool
	queue                           []snap
	shown                           snap
	unread                          func(at time.Duration) bool // the HUD's readings fail
	frozen                          func(at time.Duration) bool // the HUD is gone
	danger                          func(at time.Duration) bool

	killAt, lootAt, noLootAt, hitAt, potionAt time.Time
	strikeAt, strikeUntil                     time.Time // a tapped attack: when, and until when it swings
	lootable                                  int
	slotUnread                                bool
	start                                     time.Time
	log                                       []tick
}

type mob struct {
	x, y         float64
	hp           float64
	forbidden    bool
	unwanted     bool
	invulnerable bool
	chase        bool
	noMark       bool // the screen shows no mark the engine finds on it
	dps          float64
}

// snap is what one captured frame shows.
type snap struct {
	at        time.Time
	target    bool
	forbidden bool
	unwanted  bool
	hp        float64
	yaw       float64
	inSight   bool
	dist      float64
	distAt    time.Time
	distRead  bool
	selfHP    float64
	hit       bool
	foes      bool
	kill      bool
	loot      bool
	noLoot    bool
	danger    bool
	unread    bool
	frozen    bool
	noMark    bool
	seen      []Foe   // the enemies in view, the target among them
	low       float64 // the target's mark below its line, degrees
	potion    state.Tri
	strike    bool // the tapped attack's slot is ready
	on        bool
}

// tick is one control period: what the engine decided on what it saw.
type tick struct {
	at   time.Duration
	out  Output
	dist float64 // to the target, the truth
	yaw  float64 // how far right of the camera's view the target stands, the truth
	seen bool    // a target is selected and on the screen
}

var epoch = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

func newWorld(mobs ...*mob) *world {
	w := &world{now: epoch, start: epoch, selfHP: 1, mobs: mobs, held: map[string]bool{},
		speed: 5, reach: 3, dps: 0.25, arc: 90, lockRange: 15, autoLock: true,
		smooth: 80 * time.Millisecond, pxPerDeg: 7.2, hfov: 74.8,
		frameEvery: 125 * time.Millisecond, frameLag: 150 * time.Millisecond, distEvery: 300 * time.Millisecond}
	for _, m := range mobs {
		if m.hp == 0 {
			m.hp = 1
		}
	}
	w.capture()
	w.shown = w.queue[0]
	w.queue = nil
	return w
}

func norm(deg float64) float64 {
	for deg > 180 {
		deg -= 360
	}
	for deg <= -180 {
		deg += 360
	}
	return deg
}

func (w *world) distTo(m *mob) float64 { return math.Hypot(m.x-w.x, m.y-w.y) }

// bearing is how far right of the camera's view a mob stands.
func (w *world) bearing(m *mob) float64 {
	return norm(math.Atan2(m.x-w.x, m.y-w.y)*180/math.Pi - w.yaw)
}

func (w *world) since() time.Duration { return w.now.Sub(w.start) }

func (w *world) attacking() bool { return w.held["F10"] || w.on || w.now.Before(w.strikeUntil) }

func (w *world) capture() {
	at := w.since()
	s := snap{at: w.now, selfHP: w.selfHP, hit: !w.hitAt.IsZero() && w.now.Sub(w.hitAt) <= 3*time.Second,
		kill:   !w.killAt.IsZero() && w.now.Sub(w.killAt) <= 1500*time.Millisecond,
		loot:   !w.lootAt.IsZero() && w.now.Sub(w.lootAt) <= time.Second,
		noLoot: !w.noLootAt.IsZero() && w.now.Sub(w.noLootAt) <= time.Second, on: w.on,
		unread: w.unread != nil && w.unread(at), frozen: w.frozen != nil && w.frozen(at),
		danger: w.danger != nil && w.danger(at),
		strike: w.strikeAt.IsZero() || w.now.Sub(w.strikeAt) > 500*time.Millisecond}
	switch {
	case w.slotUnread:
		s.potion = state.Unknown
	case w.potionAt.IsZero() || w.now.Sub(w.potionAt) > 3*time.Second:
		s.potion = state.True
	default:
		s.potion = state.False
	}
	for _, m := range w.mobs {
		if !m.forbidden && math.Abs(w.bearing(m)) <= w.hfov/2 && w.distTo(m) <= 30 && m != w.target {
			s.foes = true
		}
	}
	for _, m := range w.mobs {
		if b := w.bearing(m); !m.forbidden && !m.noMark && math.Abs(b) <= w.hfov/2 && w.distTo(m) <= 30 {
			// a name plate is a set height on the screen near by and shrinks far off
			s.seen = append(s.seen, Foe{Yaw: b, Size: math.Min(0.025, 0.2/math.Max(w.distTo(m), 1))})
		}
	}
	if m := w.target; m != nil {
		s.target, s.forbidden, s.unwanted, s.hp, s.noMark = true, m.forbidden, m.unwanted, m.hp, m.noMark
		s.yaw = w.bearing(m)
		s.low = w.markLow - w.pitched
		s.inSight = math.Abs(s.yaw) <= w.hfov/2
		if w.lastDist.IsZero() || w.now.Sub(w.lastDist) >= w.distEvery || !w.distRead {
			// the distance is read less often than a frame, in whole units
			w.dist, w.distAt, w.distRead, w.lastDist = math.Round(w.distTo(m)), w.now, true, w.now
		}
		s.dist, s.distAt, s.distRead = w.dist, w.distAt, w.distRead
	} else {
		w.distRead = false
	}
	w.queue = append(w.queue, s)
	w.lastFrame = w.now
}

func (w *world) step(dt time.Duration) {
	s := dt.Seconds()
	w.now = w.now.Add(dt)
	w.yaw += (w.yawSet - w.yaw) * (1 - math.Exp(-s/w.smooth.Seconds()))
	fx, fy := math.Sin(w.yaw*math.Pi/180), math.Cos(w.yaw*math.Pi/180)
	var dx, dy float64
	if w.held["W"] {
		dx, dy = dx+fx, dy+fy
	}
	if w.held["S"] {
		dx, dy = dx-fx, dy-fy
	}
	if w.held["D"] {
		dx, dy = dx+fy, dy-fx
	}
	if w.held["A"] {
		dx, dy = dx-fy, dy+fx
	}
	if w.attacking() {
		if w.target == nil && w.autoLock {
			w.lockNearest(nil)
		}
		if m := w.target; m != nil {
			d := w.distTo(m)
			if w.autoApproach && d > w.reach-0.5 {
				dx, dy = (m.x-w.x)/d, (m.y-w.y)/d
			}
			if d <= w.reach && math.Abs(w.bearing(m)) <= w.arc/2 && !m.invulnerable {
				m.hp -= w.dps * s
			}
		}
	}
	if nx, ny := w.x+dx*w.speed*s, w.y+dy*w.speed*s; w.blocked == nil || !w.blocked(nx, ny) {
		w.x, w.y = nx, ny
	}
	for _, m := range w.mobs {
		d := w.distTo(m)
		if m.chase && d > 2 {
			m.x += (w.x - m.x) / d * 3 * s
			m.y += (w.y - m.y) / d * 3 * s
		}
		if m.dps > 0 && d <= 2.5 {
			w.selfHP -= m.dps * s
			w.hitAt = w.now
		}
	}
	if m := w.target; m != nil && (m.hp <= 0 || w.despawnAt > 0 && m.hp <= w.despawnAt) {
		if m.hp <= 0 {
			w.killAt = w.now
			w.lootable++
		}
		w.mobs = slices.DeleteFunc(w.mobs, func(o *mob) bool { return o == m })
		w.target = nil
	}
	if w.now.Sub(w.lastFrame) >= w.frameEvery {
		w.capture()
	}
	for len(w.queue) > 0 && !w.now.Before(w.queue[0].at.Add(w.frameLag)) {
		w.shown, w.queue = w.queue[0], w.queue[1:]
	}
}

// lockNearest selects the nearest enemy in range that is not skip.
func (w *world) lockNearest(skip *mob) {
	near := slices.Clone(w.mobs)
	sort.Slice(near, func(i, j int) bool { return w.distTo(near[i]) < w.distTo(near[j]) })
	for _, m := range near {
		if m != skip && w.distTo(m) <= w.lockRange {
			w.target = m
			return
		}
	}
}

// apply takes the engine's output as the game's input.
func (w *world) apply(out Output) {
	w.held = map[string]bool{}
	for _, k := range out.Hold {
		w.held[k] = true
	}
	w.yawSet += float64(out.DX) / w.pxPerDeg
	if w.pitchPx != 0 {
		w.pitched += float64(out.DY) / w.pitchPx
	}
	for _, t := range out.Taps {
		switch t.Key {
		case "TAB":
			if !w.tabInView {
				w.lockNearest(w.target)
				break
			}
			if w.tabAhead {
				var ahead *mob
				for _, m := range w.mobs {
					if m != w.target && math.Abs(w.bearing(m)) <= w.hfov/2 && w.distTo(m) <= w.lockRange &&
						(ahead == nil || math.Abs(w.bearing(m)) < math.Abs(w.bearing(ahead))) {
						ahead = m
					}
				}
				if ahead != nil {
					w.target = ahead
				}
				break
			}
			for _, m := range w.mobs {
				if m != w.target && math.Abs(w.bearing(m)) <= w.hfov/2 && w.distTo(m) <= w.lockRange {
					w.target = m
					break
				}
			}
		case "ESC":
			w.target = nil
		case "T":
			w.on = !w.on
		case "F10":
			w.strikeAt, w.strikeUntil = w.now, w.now.Add(time.Duration(t.HoldMS)*time.Millisecond)
		case "F":
			if w.lootable > 0 {
				w.lootable--
				w.lootAt = w.now
			} else {
				w.noLootAt = w.now
			}
		case "X":
			if w.potionAt.IsZero() || w.now.Sub(w.potionAt) > 3*time.Second {
				w.selfHP = math.Min(1, w.selfHP+0.4)
				w.potionAt = w.now
			}
		}
	}
}

// fight runs the engine in the world until it is done or max passes.
func (w *world) fight(e *Engine, max time.Duration) Result {
	const period = 10 * time.Millisecond
	for w.since() < max {
		var f Facts = w
		if w.sight {
			f = seeing{w}
		}
		out := e.Tick(w.now, f)
		w.apply(out)
		t := tick{at: w.since(), out: out}
		if m := w.target; m != nil {
			t.dist, t.yaw = w.distTo(m), w.bearing(m)
			t.seen = math.Abs(t.yaw) <= w.hfov/2
		}
		w.log = append(w.log, t)
		if out.Done {
			return out.Result
		}
		w.step(period)
	}
	return Result{Outcome: "running"}
}

// the world as the engine's facts: what the last frame shown says

func (w *world) Holds(role string) state.Tri {
	s := w.shown
	if role == RoleFrozen {
		return tri(s.frozen)
	}
	if s.unread || s.frozen {
		return state.Unknown
	}
	of := func(b bool) state.Tri {
		if !s.target {
			return state.Unknown
		}
		return tri(b)
	}
	switch role {
	case RoleTarget:
		return tri(s.target)
	case RoleForbidden:
		return of(s.forbidden)
	case RoleWanted:
		return of(!s.unwanted && !s.forbidden)
	case RoleHit:
		return tri(s.hit)
	case RoleFoes:
		return tri(s.foes)
	case RoleKill:
		return tri(s.kill)
	case RoleLoot:
		return tri(s.loot)
	case RoleRejectLoot:
		return tri(s.noLoot)
	case RoleDanger:
		return tri(s.danger)
	case RoleRotationOn:
		return tri(s.on)
	case RoleExit, RoleRejectRange:
		return state.False
	case SlotRole("potion"):
		return s.potion
	case WhenRole("potion"):
		return tri(s.selfHP <= 0.4)
	case SlotRole("strike"):
		return tri(s.strike)
	}
	return state.Unknown
}

func (w *world) Number(role string) (float64, time.Time, bool) {
	s := w.shown
	if s.unread || s.frozen {
		return 0, time.Time{}, false
	}
	switch role {
	case RoleTargetHP:
		return s.hp, s.at, s.target
	case RoleDistance:
		return s.dist, s.distAt, s.target && s.distRead
	case RoleSelfHP:
		return s.selfHP, s.at, true
	}
	return 0, time.Time{}, false
}

func (w *world) Bearing() (float64, float64, time.Time, bool) {
	s := w.shown
	return s.yaw, s.low, s.at, s.target && s.inSight && !s.unread && !s.frozen && !s.noMark
}

// seeing is the world with a detector on its frames: it also says where
// the enemies in view are.
type seeing struct{ *world }

func (s seeing) Foes() ([]Foe, time.Time, bool) {
	sh := s.shown
	return sh.seen, sh.at, !sh.unread && !sh.frozen
}

// helpers over a fight's log

func (w *world) tapped(key string) []time.Duration {
	var at []time.Duration
	for _, t := range w.log {
		for _, tap := range t.out.Taps {
			if tap.Key == key {
				at = append(at, t.at)
			}
		}
	}
	return at
}

func (w *world) heldFor(key string) time.Duration {
	var d time.Duration
	for _, t := range w.log {
		if slices.Contains(t.out.Hold, key) {
			d += 10 * time.Millisecond
		}
	}
	return d
}

func (w *world) phases() []string {
	var out []string
	for _, t := range w.log {
		if p := t.out.Trace.Phase; len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}
