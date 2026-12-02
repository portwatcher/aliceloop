package node

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sync"
	"time"
)

// decimal is one complete signed decimal, as AliceCompare reads numbers.
var decimal = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)

// Previous makes AliceCompare compare a number with its own recent past:
// the node keeps every reading it took of Left over the last WithinMS, and
// op "lt" hits when the number now is below the highest of them (it fell),
// "gt" when it is above the lowest (it rose). A pass that reads the number
// for the first time, or after WithinMS without a reading, misses: there
// is nothing to compare with. A game's health bar is the use: below its
// maximum it may be regenerating after a fight or falling under attack,
// and only the second calls for a defence.
//
//	{"left": {"name": "hp", "node": "Hp.Cur", "kind": "number"}, "op": "lt", "previous": {"within_ms": 5000}}
type Previous struct {
	WithinMS int `json:"within_ms"`
}

func (p Previous) validate(op string) error {
	if op != "lt" && op != "gt" {
		return fmt.Errorf("%s previous compares with op lt (fell) or gt (rose), not %q", Compare, op)
	}
	if p.WithinMS < 100 || p.WithinMS > 600000 {
		return fmt.Errorf("%s previous within_ms must be 100–600000", Compare)
	}
	return nil
}

// Trend keeps the readings AliceCompare's previous mode compares with, for
// one session, by node and reading.
type Trend struct {
	mu   sync.Mutex
	seen map[string][]trendPoint
}

type trendPoint struct {
	at time.Time
	v  string
	r  *big.Rat
}

// Observe records value, read by node at at, and says whether it fell
// below (op lt) or rose above (op gt) the readings of the last within; ok
// is false when there were none. A value that is not one decimal number is
// an error and is not recorded.
func (t *Trend) Observe(node string, p CompareParams, value string, at time.Time) (hit bool, against string, err error) {
	return t.observe(node, p, value, at, true)
}

// Peek is Observe without recording value: what the comparison says now,
// leaving the readings as they were. A rehearsal tests the states a run
// would not have reached on a frame this way, so they do not feed
// readings into a window the run would never have read then.
func (t *Trend) Peek(node string, p CompareParams, value string, at time.Time) (hit bool, against string, err error) {
	return t.observe(node, p, value, at, false)
}

func (t *Trend) observe(node string, p CompareParams, value string, at time.Time, record bool) (hit bool, against string, err error) {
	if p.Previous == nil {
		return false, "", errors.New("AliceCompare: no previous block")
	}
	r, ok := new(big.Rat).SetString(value)
	if !ok || !decimal.MatchString(value) {
		return false, "", fmt.Errorf("%s reading %s %q is not one decimal number", Compare, p.Left.Name, value)
	}
	key := node + "\x00" + p.Left.Name
	window := time.Duration(p.Previous.WithinMS) * time.Millisecond
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen == nil {
		t.seen = map[string][]trendPoint{}
	}
	kept := t.seen[key][:0]
	var best *trendPoint
	for _, pt := range t.seen[key] {
		if at.Sub(pt.at) > window || pt.at.After(at) {
			continue
		}
		kept = append(kept, pt)
		if best == nil || p.Op == "lt" && pt.r.Cmp(best.r) > 0 || p.Op == "gt" && pt.r.Cmp(best.r) < 0 {
			b := pt
			best = &b
		}
	}
	if record {
		kept = append(kept, trendPoint{at: at, v: value, r: r})
	}
	t.seen[key] = kept
	if best == nil {
		return false, "", nil
	}
	c := r.Cmp(best.r)
	return p.Op == "lt" && c < 0 || p.Op == "gt" && c > 0, best.v, nil
}
