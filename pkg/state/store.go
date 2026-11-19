package state

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// Raw is one reading on one frame: what the recognition returned, as the
// evidence records it whether or not a field took it.
type Raw struct {
	Hit   bool    `json:"hit"`
	Text  string  `json:"text,omitempty"`
	Count int     `json:"count,omitempty"`
	MS    float64 `json:"ms"`
	Error string  `json:"error,omitempty"`
	// fresh is false for a reading not due on this frame: its last value
	// stands in, but gives no field a new observation on its own.
	fresh bool
}

// Value is a field's value; which members count depends on the type: Bool
// for a bool, Num for a number, Num and Max for a gauge, Text for an enum
// or a text.
type Value struct {
	Bool bool    `json:"bool,omitempty"`
	Num  float64 `json:"num,omitempty"`
	Max  float64 `json:"max,omitempty"`
	Text string  `json:"text,omitempty"`
}

// Format writes v for the field's type: "true", "12", "767/919", "dialogue".
func (v Value) Format(typ string) string {
	switch typ {
	case TypeBool:
		return strconv.FormatBool(v.Bool)
	case TypeNumber:
		return strconv.FormatFloat(v.Num, 'f', -1, 64)
	case TypeGauge:
		return strconv.FormatFloat(v.Num, 'f', -1, 64) + "/" + strconv.FormatFloat(v.Max, 'f', -1, 64)
	}
	return v.Text
}

type point struct {
	at time.Time
	v  float64
}

type fieldState struct {
	spec      FieldSpec
	has       bool
	Value     Value
	Confirmed time.Time
	Changed   time.Time
	Source    string
	window    []float64
	pending   *Value
	pendingN  int
	rejects   int
	hist      []point
	epoch     time.Time
}

func (f *fieldState) known(now time.Time) bool {
	return f.has && now.Sub(f.Confirmed) <= time.Duration(f.spec.Estimate.hold())*time.Millisecond
}

// extreme is the highest (high) or lowest value accepted since from, the
// current one included.
func (f *fieldState) extreme(from time.Time, high bool) float64 {
	out := f.Value.Num
	for _, p := range f.hist {
		if p.at.Before(from) {
			continue
		}
		if high && p.v > out || !high && p.v < out {
			out = p.v
		}
	}
	return out
}

func (f *fieldState) reset() {
	*f = fieldState{spec: f.spec}
}

// ReplayAfter is how much later the same picture counts as a new capture
// of a still screen rather than another recognition of the same frame.
const ReplayAfter = 150 * time.Millisecond

// Store is one run's estimated state. It is safe for concurrent use: the
// dispatch's recognitions and a skill's capture loop update and judge it.
type Store struct {
	mu       sync.Mutex
	spec     Spec
	fields   map[string]*fieldState
	order    []string
	lastRead map[string]time.Time
	lastRaw  map[string]Raw
	last     Frame
	frames   int
	clock    time.Time
	agent    agentState
}

// NewStore returns an empty state for spec, which must have passed
// Validate.
func NewStore(spec Spec) *Store {
	s := &Store{spec: spec, fields: map[string]*fieldState{}, lastRead: map[string]time.Time{}, lastRaw: map[string]Raw{}}
	for _, f := range spec.Fields {
		s.fields[f.Name] = &fieldState{spec: f}
		s.order = append(s.order, f.Name)
	}
	return s
}

// Spec is the declaration the store was made for.
func (s *Store) Spec() Spec { return s.spec }

// Frame is what one update did: the readings read on the frame, the fields
// whose value changed, and the observations an estimator rejected.
type Frame struct {
	Key      uint64            `json:"key"`
	At       time.Time         `json:"at"`
	Readings map[string]Raw    `json:"readings,omitempty"`
	Changes  map[string]Change `json:"changes,omitempty"`
	Rejected map[string]string `json:"rejected,omitempty"`
}

// Change is one field's value before and after an update ("" when it was
// not known).
type Change struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// frameView is the state during an update: the fields as updated so far
// and the frame's readings.
type frameView struct {
	s   *Store
	raw map[string]Raw
	at  time.Time
}

func (v frameView) field(name string) (*fieldState, bool) {
	if f, ok := v.s.fields[name]; ok {
		return f, ok
	}
	return v.s.builtin(name, v.at)
}

func (v frameView) reading(name string) (Raw, bool) {
	r, ok := v.raw[name]
	return r, ok && r.Error == ""
}

func (v frameView) now() time.Time { return v.at }

// Update reads the frame through o and updates every field. key identifies
// the frame: a second update with the key of the last one changes nothing
// and returns the same record, so every recognition judging one frame can
// ask for the update. A reading whose node errs is recorded with the error
// and gives no observation.
func (s *Store) Update(now time.Time, key uint64, o node.Observer) Frame {
	return s.update(now, key, o, nil)
}

// update is Update; only, when not nil, names the fields to update, the
// others keeping their values and reading nothing (UpdateFor).
func (s *Store) update(now time.Time, key uint64, o node.Observer, only map[string]bool) Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	replay := false
	if s.frames > 0 && key == s.last.Key {
		// the same picture again: several recognitions judging one frame
		// share one update, but a still screen captured later confirms its
		// fields again, from the readings of that picture, read once
		if now.Sub(s.last.At) < ReplayAfter {
			return s.last
		}
		replay = true
	}
	s.frames++
	s.clock = now
	fr := Frame{Key: key, At: now, Readings: map[string]Raw{}, Changes: map[string]Change{}, Rejected: map[string]string{}}
	v := frameView{s: s, raw: map[string]Raw{}, at: now}
	readings := map[string]ReadingSpec{}
	for _, r := range s.spec.Readings {
		readings[r.Name] = r
	}
	decided := map[string]bool{}
	read := func(name string) {
		if decided[name] {
			return
		}
		decided[name] = true
		r := readings[name]
		if r.ValidWhen != nil && r.ValidWhen.eval(v) != True {
			return
		}
		if raw, ok := s.lastRaw[name]; ok && replay {
			// the picture read before confirms its fields again; the
			// schedule keeps the time it was read. One dispatch round
			// judges one capture for a second and more when nothing
			// matches, and a read time moved on each replay starved the
			// readings with every_ms: the tracker went unread (live,
			// 2026-11-14)
			raw.fresh = true
			v.raw[name] = raw
			return
		}
		if last, ok := s.lastRead[name]; ok && now.Sub(last) < time.Duration(r.EveryMS)*time.Millisecond {
			if raw, ok := s.lastRaw[name]; ok {
				raw.fresh = false
				v.raw[name] = raw
			}
			return
		}
		start := time.Now()
		obs, err := o.Observe(r.Node)
		raw := Raw{Hit: obs.Hit, Text: obs.Value(node.KindText), Count: obs.Count, MS: float64(time.Since(start).Microseconds()) / 1000, fresh: true}
		if err != nil {
			raw = Raw{Error: err.Error(), MS: raw.MS, fresh: true}
		}
		s.lastRead[name], s.lastRaw[name] = now, raw
		v.raw[name], fr.Readings[name] = raw, raw
	}
	for _, name := range s.order {
		if only != nil && !only[name] {
			continue
		}
		f := s.fields[name]
		for _, r := range f.spec.readings() {
			read(r)
		}
		before, had := f.Value.Format(f.spec.Type), f.has
		s.invalidate(f)
		obs, ok, why := observe(f.spec, v)
		if !ok {
			if why != "" {
				fr.Rejected[name] = why
			}
		} else if reason := s.accept(f, obs, now); reason != "" {
			fr.Rejected[name] = reason
		}
		after := f.Value.Format(f.spec.Type)
		if f.has != had || f.has && after != before {
			c := Change{To: after}
			if had {
				c.From = before
			}
			if !f.has {
				c.To = ""
			}
			fr.Changes[name] = c
		}
	}
	s.progressed(fr, now)
	s.settle(now)
	s.excuse(now)
	s.last = fr
	return fr
}

// readings are the readings a field's observation needs.
func (f FieldSpec) readings() []string {
	var out []string
	if f.From != "" {
		out = append(out, f.From)
	}
	for _, c := range f.Cases {
		c.When.walk(func(l Cond) {
			if l.Reading != "" && !slices.Contains(out, l.Reading) {
				out = append(out, l.Reading)
			}
		})
	}
	return out
}

// invalidate forgets f when a field it depends on changed since f's value
// was taken: a new target's distance is not the old one's.
func (s *Store) invalidate(f *fieldState) {
	var latest time.Time
	for _, name := range f.spec.InvalidateOn {
		if o := s.fields[name]; o != nil && o.Changed.After(latest) {
			latest = o.Changed
		}
	}
	if f.has && latest.After(f.epoch) {
		f.reset()
	}
	f.epoch = maxTime(f.epoch, latest)
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// accept runs the estimators on one observation and takes it when they
// pass; it returns why it was not taken ("" when it was, or when it only
// counts toward a confirmation).
func (s *Store) accept(f *fieldState, obs Value, now time.Time) string {
	e := f.spec.Estimate
	numeric := f.spec.Type == TypeNumber || f.spec.Type == TypeGauge
	if numeric && e.Median > 1 {
		f.window = append(f.window, obs.Num)
		if len(f.window) > e.Median {
			f.window = f.window[len(f.window)-e.Median:]
		}
		obs.Num = median(f.window)
	}
	if numeric && f.known(now) {
		if e.Monotonic == "up" && obs.Num < f.Value.Num || e.Monotonic == "down" && obs.Num > f.Value.Num {
			return fmt.Sprintf("%s against monotonic %s from %s", obs.Format(f.spec.Type), e.Monotonic, f.Value.Format(f.spec.Type))
		}
		if e.MaxRatePerS > 0 {
			dt := max(now.Sub(f.Confirmed).Seconds(), 0.05)
			if d := obs.Num - f.Value.Num; d > e.MaxRatePerS*dt || -d > e.MaxRatePerS*dt {
				f.rejects++
				if f.rejects < e.acceptAfter() {
					return fmt.Sprintf("%s moved too fast from %s", obs.Format(f.spec.Type), f.Value.Format(f.spec.Type))
				}
			}
		}
	}
	f.rejects = 0
	if f.has && obs == f.Value {
		f.pending, f.pendingN = nil, 0
		f.Confirmed = now
		f.addHistory(now)
		return ""
	}
	if f.pending != nil && *f.pending == obs {
		f.pendingN++
	} else {
		p := obs
		f.pending, f.pendingN = &p, 1
	}
	need := max(e.Confirm, 1)
	if e.Keep > 0 {
		need = 1
		if f.known(now) {
			need = e.Keep
		}
	}
	if f.pendingN < need {
		return ""
	}
	f.pending, f.pendingN = nil, 0
	f.Value, f.has, f.Confirmed, f.Changed = obs, true, now, now
	f.Source = f.spec.From
	f.addHistory(now)
	return ""
}

func (f *fieldState) addHistory(now time.Time) {
	if f.spec.Type != TypeNumber && f.spec.Type != TypeGauge {
		return
	}
	f.hist = append(f.hist, point{now, f.Value.Num})
	cut := now.Add(-time.Duration(f.spec.Estimate.trend()) * time.Millisecond)
	i := 0
	for i < len(f.hist)-1 && f.hist[i].at.Before(cut) {
		i++
	}
	f.hist = f.hist[i:]
}

func median(xs []float64) float64 {
	s := slices.Clone(xs)
	slices.Sort(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// Eval judges c on the state as it stands at now.
func (s *Store) Eval(c Cond, now time.Time) Tri {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settle(now)
	return c.eval(frameView{s: s, at: now})
}

// TryEval is Eval when the store is free, ok false at once while an
// update holds it: an update reads its frame (OCR) under the store's lock,
// and a loop that must not wait for it (a fight's control, every 10 ms)
// judges on what it knew instead.
func (s *Store) TryEval(c Cond, now time.Time) (Tri, bool) {
	if !s.mu.TryLock() {
		return Unknown, false
	}
	defer s.mu.Unlock()
	s.settle(now)
	return c.eval(frameView{s: s, at: now}), true
}

// TryNumber is Number when the store is free, ok false at once while an
// update holds it (TryEval).
func (s *Store) TryNumber(name string, now time.Time) (v, max float64, at time.Time, known, ok bool) {
	if !s.mu.TryLock() {
		return 0, 0, time.Time{}, false, false
	}
	defer s.mu.Unlock()
	f, has := s.fields[name]
	if !has || f.spec.Type != TypeNumber && f.spec.Type != TypeGauge || !f.known(now) {
		return 0, 0, time.Time{}, false, true
	}
	return f.Value.Num, f.Value.Max, f.Confirmed, true, true
}

// FieldView is one field as a snapshot shows it.
type FieldView struct {
	Value  string  `json:"value"`
	Known  bool    `json:"known"`
	AgeMS  float64 `json:"age_ms,omitempty"`
	Source string  `json:"source,omitempty"`
}

// Snapshot is every field at now; a field never known has an empty value.
func (s *Store) Snapshot(now time.Time) map[string]FieldView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]FieldView, len(s.fields))
	for name, f := range s.fields {
		fv := FieldView{Known: f.known(now), Source: f.Source}
		if f.has {
			fv.Value = f.Value.Format(f.spec.Type)
			fv.AgeMS = float64(now.Sub(f.Confirmed).Milliseconds())
		}
		out[name] = fv
	}
	for name := range builtins {
		if f, _ := s.builtin(name, now); f.has {
			out[name] = FieldView{Value: f.Value.Format(f.spec.Type), Known: true}
		}
	}
	return out
}

// Values is the snapshot's known values only, for a compact timeline.
func (s *Store) Values(now time.Time) map[string]string {
	out := map[string]string{}
	for name, fv := range s.Snapshot(now) {
		if fv.Known {
			out[name] = fv.Value
		}
	}
	return out
}

// Names lists the declared fields in order.
func (s *Store) Names() []string { return slices.Clone(s.order) }

// LastFrame is the record of the last update.
func (s *Store) LastFrame() Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.last
	f.Readings, f.Changes, f.Rejected = maps.Clone(f.Readings), maps.Clone(f.Changes), maps.Clone(f.Rejected)
	return f
}

// Number is a number's or a gauge's value at now, for a skill that
// computes with it rather than judging a condition: the value, a gauge's
// maximum (0 for a number), when a reading last confirmed it, and whether
// it is known (read and not gone stale). Another type of field is never
// known here.
func (s *Store) Number(name string, now time.Time) (v, max float64, at time.Time, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.fields[name]
	if !ok || f.spec.Type != TypeNumber && f.spec.Type != TypeGauge || !f.known(now) {
		return 0, 0, time.Time{}, false
	}
	return f.Value.Num, f.Value.Max, f.Confirmed, true
}
