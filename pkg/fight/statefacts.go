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

// Frame says the state was updated from a frame captured at at.
func (f *StateFacts) Frame(at time.Time) {
	f.mu.Lock()
	f.frameAt = at
	f.mu.Unlock()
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
	return f.store.Eval(c, now)
}

func (f *StateFacts) Number(role string) (float64, time.Time, bool) {
	now, ok := f.fresh()
	field, has := f.numbers[role]
	if !ok || !has {
		return 0, time.Time{}, false
	}
	v, max, at, known := f.store.Number(field, now)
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
