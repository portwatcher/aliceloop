package fight

import (
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// Store is what a fight reads of the recipe's state (state.Store).
type Store interface {
	Eval(c state.Cond, now time.Time) state.Tri
	Number(name string, now time.Time) (v, max float64, at time.Time, known bool)
}

// tryStore is a Store that says it is busy rather than wait (state.Store):
// it reads a frame under its lock, OCR and all, and a fight's control loop
// that waited for it ran 10 to 25 times a second instead of 100, the
// camera turning a step at a time (live, 2026-11-20).
type tryStore interface {
	TryEval(c state.Cond, now time.Time) (state.Tri, bool)
	TryNumber(name string, now time.Time) (v, max float64, at time.Time, known, ok bool)
}

// kept is a number as last read off the store.
type kept struct {
	v, max float64
	at     time.Time
	known  bool
}

// StaleFrame is how old the last frame may be by default (SetStale, from
// the profile's Timing.StaleMS): past it nothing is known, so that no key
// lands on what the screen showed a while ago (a dialogue opened since, a
// death's choices).
const StaleFrame = 500 * time.Millisecond

// StateFacts are a fight's facts read from the recipe's state: a role's
// condition judged on the store, a number taken from its field. The
// target's bearing comes from whoever measures the frame (SetBearing).
// One goroutine captures frames and updates the state, another judges:
// it is safe for both.
type StateFacts struct {
	store   Store
	conds   map[string]state.Cond
	numbers map[string]string
	stale   time.Duration

	mu        sync.Mutex
	now       time.Time
	frameAt   time.Time
	yaw       float64
	pitch     float64
	bearingAt time.Time
	bearingOK bool
	foes      []Foe
	foesAt    time.Time
	foesOK    bool

	// what the store last said of each role and number, for a tick that
	// finds it busy: refreshed whenever the store is free, and after every
	// update of it
	kmu   sync.Mutex
	holds map[string]state.Tri
	nums  map[string]kept
}

// NewStateFacts reads the roles' conditions (Spec.Compile) and the
// numbers' fields (Spec.Numbers) from store.
func NewStateFacts(store Store, conds map[string]state.Cond, numbers map[string]string) *StateFacts {
	return &StateFacts{store: store, conds: conds, numbers: numbers, stale: StaleFrame}
}

// SetStale sets how old the last frame may be before nothing is known: a
// game whose frame takes long to read (its OCR) needs more than the
// default; 0 keeps it.
func (f *StateFacts) SetStale(d time.Duration) {
	if d > 0 {
		f.mu.Lock()
		f.stale = d
		f.mu.Unlock()
	}
}

// At sets the moment the facts are judged at, before a tick.
func (f *StateFacts) At(now time.Time) Facts {
	f.mu.Lock()
	f.now = now
	f.mu.Unlock()
	return f
}

// Frame says the state was updated from a frame captured at at; what the
// store now says of the roles and numbers is kept for the ticks that find
// it busy with the next frame.
func (f *StateFacts) Frame(at time.Time) {
	f.mu.Lock()
	f.frameAt = at
	now := f.now
	f.mu.Unlock()
	if _, ok := f.store.(tryStore); !ok {
		return
	}
	if now.Before(at) {
		now = at
	}
	for role, c := range f.conds {
		f.keep(role, f.store.Eval(c, now))
	}
	for _, field := range f.numbers {
		v, max, vat, known := f.store.Number(field, now)
		f.keepNumber(field, kept{v, max, vat, known})
	}
}

func (f *StateFacts) keep(role string, v state.Tri) {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	if f.holds == nil {
		f.holds = map[string]state.Tri{}
	}
	f.holds[role] = v
}

func (f *StateFacts) keepNumber(field string, k kept) {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	if f.nums == nil {
		f.nums = map[string]kept{}
	}
	f.nums[field] = k
}

// held is what the store last said of role: Unknown before it said any.
func (f *StateFacts) held(role string) state.Tri {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	if v, ok := f.holds[role]; ok {
		return v
	}
	return state.Unknown
}

func (f *StateFacts) heldNumber(field string) kept {
	f.kmu.Lock()
	defer f.kmu.Unlock()
	return f.nums[field]
}

// BearingHold is how long the last place the target's mark was seen at
// stands when the frames after it miss the mark (a flash over the plate, a
// frame the colour fell short on): the engine turns on from it, less what
// it turned since. Wiped by each miss, the camera's turn started again from
// rest every few frames and crept at the target in jerks (live,
// 2026-11-18: the mark on four frames in five).
const BearingHold = 400 * time.Millisecond

// SetBearing is the target's place on the frame captured at at; ok false
// when the frame does not show it, which keeps the last place seen for
// BearingHold.
func (f *StateFacts) SetBearing(yaw, pitch float64, at time.Time, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !ok {
		if f.bearingOK && at.Sub(f.bearingAt) > BearingHold {
			f.bearingOK = false
		}
		return
	}
	f.yaw, f.pitch, f.bearingAt, f.bearingOK = yaw, pitch, at, true
}

// fresh gives the moment of judging, and whether a recent frame backs it.
func (f *StateFacts) fresh() (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now, !f.frameAt.IsZero() && f.now.Sub(f.frameAt) <= f.stale
}

func (f *StateFacts) Holds(role string) state.Tri {
	now, ok := f.fresh()
	c, has := f.conds[role]
	if !ok || !has {
		return state.Unknown
	}
	if ts, can := f.store.(tryStore); can {
		if v, got := ts.TryEval(c, now); got {
			f.keep(role, v)
			return v
		}
		return f.held(role)
	}
	return f.store.Eval(c, now)
}

func (f *StateFacts) Number(role string) (float64, time.Time, bool) {
	now, ok := f.fresh()
	field, has := f.numbers[role]
	if !ok || !has {
		return 0, time.Time{}, false
	}
	var v, max float64
	var at time.Time
	var known bool
	if ts, can := f.store.(tryStore); can {
		var got bool
		if v, max, at, known, got = ts.TryNumber(field, now); got {
			f.keepNumber(field, kept{v, max, at, known})
		} else {
			k := f.heldNumber(field)
			v, max, at, known = k.v, k.max, k.at, k.known
		}
	} else {
		v, max, at, known = f.store.Number(field, now)
	}
	if !known {
		return 0, time.Time{}, false
	}
	if max > 0 {
		v /= max
	}
	return v, at, true
}

func (f *StateFacts) Bearing() (float64, float64, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	held := f.now.Sub(f.bearingAt) <= BearingHold+StaleFrame
	return f.yaw, f.pitch, f.bearingAt, f.bearingOK && held && !f.frameAt.IsZero() && f.now.Sub(f.frameAt) <= f.stale
}

// SetFoes are the enemies a detector found on the frame captured at at;
// ok false when the frame could not be looked at, which says nothing of
// the enemies (the fight then selects blind).
func (f *StateFacts) SetFoes(foes []Foe, at time.Time, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.foes, f.foesAt, f.foesOK = foes, at, ok
}

// Foes are the enemies in view (Sighted), while a detector looks at the
// frames: without one, or once its last frame is older than the stale
// limit, nothing is known of them.
func (f *StateFacts) Foes() ([]Foe, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.foes, f.foesAt, f.foesOK && f.now.Sub(f.foesAt) <= f.stale
}
