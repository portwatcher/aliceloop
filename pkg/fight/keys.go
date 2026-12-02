package fight

import (
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// What a press of a key came to.
const (
	// KeyOK: its slot went to cooldown.
	KeyOK = "ok"
	// KeyNoEffect: nothing changed within the wait.
	KeyNoEffect = "no_effect"
	// KeyUnknown: the key has no slot to see an effect on.
	KeyUnknown = "unknown"
)

// A key whose presses did nothing this many times in a row is unconfirmed
// (a wrong key or slot) and only tried now and then.
const (
	unconfirmedAfter = 3
	unconfirmedEvery = 5 * time.Second
	defaultInterval  = 600 * time.Millisecond
)

type keyState struct {
	spec    KeySpec
	lastTap time.Duration
	pending bool // pressed, its effect not seen yet
	tried   bool
	misses  int
	stats   map[string]int
}

func (k *keyState) count(result string) {
	if k.stats == nil {
		k.stats = map[string]int{}
	}
	k.stats[result]++
}

func (k *keyState) interval() time.Duration {
	d := defaultInterval
	if k.spec.MinIntervalMS > 0 {
		d = ms(k.spec.MinIntervalMS)
	}
	if k.misses >= unconfirmedAfter && d < unconfirmedEvery {
		d = unconfirmedEvery
	}
	return d
}

// keyDue: the key's condition holds, its slot reads ready and its own
// interval is over. An unread slot or condition is not ready: a key is
// never pressed on a guess.
func (e *Engine) keyDue(k *keyState, f Facts) bool {
	if k.pending || k.lastTap != never && e.t-k.lastTap < k.interval() {
		return false
	}
	if k.spec.When && f.Holds(WhenRole(k.spec.Name)) != state.True {
		return false
	}
	return !k.spec.Slot || f.Holds(SlotRole(k.spec.Name)) == state.True
}

// tap presses a key of the table, when the last press of any is far
// enough behind; it says whether it pressed.
func (e *Engine) tap(k *keyState, out *Output) bool {
	if e.lastTap != never && e.t-e.lastTap < ms(e.p.Timing.GapMS) {
		return false
	}
	hold := k.spec.HoldMS
	if hold <= 0 {
		hold = tapMS
	}
	out.Taps = append(out.Taps, Tap{Key: k.spec.Key, HoldMS: hold})
	k.lastTap, e.lastTap, k.tried = e.t, e.t, true
	if k.spec.Slot {
		k.pending = true
	} else {
		k.count(KeyUnknown)
	}
	if k.spec.Release {
		e.suppressUntil = e.t + ms(hold) + 120*time.Millisecond
		out.letGo(e.p.Rotation.Key)
	}
	return true
}

// confirmKeys settles the presses whose effect was awaited: the slot went
// to cooldown, or the wait ran out.
func (e *Engine) confirmKeys(f Facts) {
	for i := range e.keys {
		k := &e.keys[i]
		if !k.pending {
			continue
		}
		switch {
		case f.Holds(SlotRole(k.spec.Name)) == state.False:
			k.pending, k.misses = false, 0
			k.count(KeyOK)
		case e.t-k.lastTap > ms(e.p.Timing.KeyConfirmMS):
			k.pending = false
			k.misses++
			k.count(KeyNoEffect)
		}
	}
}

// pressFirst presses the first due key of a phase, in the table's order.
func (e *Engine) pressFirst(phase string, f Facts, out *Output) {
	for i := range e.keys {
		k := &e.keys[i]
		if k.spec.Phase != phase || phase == KeyPrepare && k.tried {
			continue
		}
		if e.keyDue(k, f) {
			e.tap(k, out)
			return
		}
	}
}

// anyKeys presses a key of phase any that is due (a potion), whatever the
// phase does.
func (e *Engine) anyKeys(f Facts, out *Output) {
	e.pressFirst(KeyAny, f, out)
}

// prepareDue: a key to press before the blows is still to press.
func (e *Engine) prepareDue(f Facts) bool {
	for i := range e.keys {
		k := &e.keys[i]
		if k.spec.Phase == KeyPrepare && !k.tried && e.keyDue(k, f) {
			return true
		}
	}
	return false
}

// keyPending: a press of the phase's keys still awaits its effect.
func (e *Engine) keyPending(phase string) bool {
	for i := range e.keys {
		if e.keys[i].spec.Phase == phase && e.keys[i].pending {
			return true
		}
	}
	return false
}

func (e *Engine) keyStats() map[string]map[string]int {
	out := map[string]map[string]int{}
	for i := range e.keys {
		if k := &e.keys[i]; len(k.stats) > 0 {
			out[k.spec.Name] = k.stats
		}
	}
	return out
}

// Unconfirmed names the keys whose presses keep doing nothing.
func (e *Engine) Unconfirmed() []string {
	var out []string
	for i := range e.keys {
		if e.keys[i].misses >= unconfirmedAfter {
			out = append(out, e.keys[i].spec.Name)
		}
	}
	return out
}
