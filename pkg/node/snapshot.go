package node

import (
	"errors"
	"fmt"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

// ErrNumericEvidence is returned by AliceSnapshot and AliceVerifyDelta for
// incomplete evidence or a mismatched change; the action fails and the
// pipeline continues with on_error. Nothing retries the external action.
var ErrNumericEvidence = errors.New("numeric evidence is missing or inconsistent")

// SnapshotParams is AliceSnapshot: on one fresh capture, record every
// reading as an exact decimal under ID before an action spends resources.
// A failed capture leaves any earlier baseline untouched.
//
//	{"id": "before_buy", "readings": [{"name": "resin", "node": "Read.Resin", "kind": "number"},
//	                                  {"name": "cost", "node": "Read.Cost", "kind": "number"}]}
type SnapshotParams struct {
	ID       string    `json:"id"`
	Readings []Reading `json:"readings"`
	// Rescans is as in RequireParams: further frames when a reading is
	// missing or malformed on the one taken.
	Rescans *int `json:"rescans,omitempty"`
}

// RescanCount is the number of further frames p allows.
func (p SnapshotParams) RescanCount() int { return rescanCount(p.Rescans) }

func (p SnapshotParams) Validate() error {
	if !validName(p.ID) {
		return fmt.Errorf("%s needs a snapshot id", Snapshot)
	}
	if _, err := validateReadings(p.Readings); err != nil {
		return fmt.Errorf("%s: %w", Snapshot, err)
	}
	for _, r := range p.Readings {
		if r.Kind != KindNumber {
			return fmt.Errorf("%s reading %s must be a number", Snapshot, r.Name)
		}
	}
	if err := validateRescans(p.Rescans); err != nil {
		return fmt.Errorf("%s: %w", Snapshot, err)
	}
	return nil
}

func (p SnapshotParams) names() []string {
	out := make([]string, len(p.Readings))
	for i, r := range p.Readings {
		out[i] = r.Name
	}
	return out
}

// VerifyDeltaParams is AliceVerifyDelta: on one fresh capture, each check's
// current reading minus the snapshot's value must equal the expected exact
// change (cond.NumericDelta: a constant, or snapshot amount × optional
// factor × sign). Check.Snapshot names a snapshot ID; Check.ROI and the
// amount/factor operands name readings captured in that snapshot.
//
//	{"readings": [{"name": "resin", "node": "Read.Resin", "kind": "number"}],
//	 "checks": [{"snapshot": "before_buy", "roi": "resin", "equals": {"amount_roi": "cost", "sign": -1}, "drift": "1"}]}
//
// drift (optional) is how far the change may exceed the expected one for a
// resource that regenerates on a timer between the snapshot and the check.
type VerifyDeltaParams struct {
	Readings []Reading           `json:"readings"`
	Checks   []cond.NumericDelta `json:"checks"`
	// Rescans is as in RequireParams: further frames when a reading is
	// missing or a change does not verify on the one taken (a counter
	// still animating), each judged whole.
	Rescans *int `json:"rescans,omitempty"`
}

// RescanCount is the number of further frames p allows.
func (p VerifyDeltaParams) RescanCount() int { return rescanCount(p.Rescans) }

func (p VerifyDeltaParams) Validate() error {
	if _, err := validateReadings(p.Readings); err != nil {
		return fmt.Errorf("%s: %w", VerifyDelta, err)
	}
	for _, r := range p.Readings {
		if r.Kind != KindNumber {
			return fmt.Errorf("%s reading %s must be a number", VerifyDelta, r.Name)
		}
	}
	if len(p.Checks) == 0 || len(p.Checks) > 16 {
		return fmt.Errorf("%s needs 1–16 checks", VerifyDelta)
	}
	if err := validateRescans(p.Rescans); err != nil {
		return fmt.Errorf("%s: %w", VerifyDelta, err)
	}
	current := map[string]bool{}
	for _, r := range p.Readings {
		current[r.Name] = true
	}
	for _, c := range p.Checks {
		if !validName(c.Snapshot) || !current[c.ROI] {
			return fmt.Errorf("%s check needs a snapshot id and a current reading: %+v", VerifyDelta, c)
		}
	}
	return nil
}

// Store keeps one run's numeric baselines. Each capture starts a new
// generation; a successful verification consumes the snapshots it used, so
// a later check cannot reuse a baseline from before an earlier purchase.
type Store struct {
	mu        sync.Mutex
	snapshots map[string]storedSnapshot
}

type storedSnapshot struct {
	cond.NumericSnapshot
	Generation int  `json:"generation"`
	Consumed   bool `json:"consumed"`
}

// Capture records p's readings from one frame.
func (s *Store) Capture(p SnapshotParams, o Observed) (cond.NumericSnapshot, error) {
	if err := p.Validate(); err != nil {
		return cond.NumericSnapshot{}, err
	}
	snap, err := cond.CaptureNumbers(p.names(), o.Values, 0)
	if err != nil {
		return cond.NumericSnapshot{}, fmt.Errorf("%w: %s: %v", ErrNumericEvidence, p.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshots == nil {
		s.snapshots = map[string]storedSnapshot{}
	}
	gen := s.snapshots[p.ID].Generation + 1
	s.snapshots[p.ID] = storedSnapshot{NumericSnapshot: snap, Generation: gen}
	return snap, nil
}

// Verify checks every delta against unconsumed snapshots on one frame and
// returns evidence for each check, including a mismatch.
func (s *Store) Verify(p VerifyDeltaParams, o Observed) ([]cond.DeltaEvidence, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var evidence []cond.DeltaEvidence
	used := map[string]bool{}
	for _, check := range p.Checks {
		snap, found := s.snapshots[check.Snapshot]
		if !found || snap.Consumed {
			return evidence, fmt.Errorf("%w: snapshot %s is missing or already verified", ErrNumericEvidence, check.Snapshot)
		}
		result, err := check.Verify(o.Values, snap.NumericSnapshot)
		evidence = append(evidence, result)
		if err != nil {
			return evidence, fmt.Errorf("%w: %v", ErrNumericEvidence, err)
		}
		used[check.Snapshot] = true
	}
	for id := range used {
		snap := s.snapshots[id]
		snap.Consumed = true
		s.snapshots[id] = snap
	}
	return evidence, nil
}
