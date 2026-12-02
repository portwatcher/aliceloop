package record

import (
	"sync"
	"time"
)

// inputRecorder is what the listener reports to: it writes the player's
// input only while the game window has the foreground. Raw input arrives
// from the whole desktop (RIDEV_INPUTSINK), so without this a password
// typed after alt-tabbing out would land in inputs.jsonl. Focus changes
// are written as events. At a focus loss the keys held are written as
// released (Synth "focus"); at a gain, and at the start, the keys already
// down are written as pressed then (Synth "focus" or "start"), so that
// their releases match and nothing is lost to a key pressed elsewhere.
type inputRecorder struct {
	mu       sync.Mutex
	log      *inputLog
	focused  func() bool
	keysDown func() []Input
	known    bool // the focus has been read once
	fg       bool
	checked  time.Time
	err      error
	absolute int // absolute mouse reports (not a camera turn), dropped
	dropped  int // inputs while the window did not have the foreground
}

func newInputRecorder(log *inputLog, focused func() bool, keysDown func() []Input) *inputRecorder {
	return &inputRecorder{log: log, focused: focused, keysDown: keysDown}
}

// emit takes one input from the listener. The focus is read for every key,
// button and wheel turn (a password's first key must not slip through)
// and at most once per MoveWindow for mouse movement.
func (r *inputRecorder) emit(in Input) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if in.Key == "" && in.Wheel == 0 && in.DX == 0 && in.DY == 0 {
		r.absolute++ // an absolute report, dropped
		return
	}
	if in.Key != "" || in.Wheel != 0 || !r.known || in.At.Sub(r.checked) >= MoveWindow {
		r.check(in.At)
	}
	if !r.fg {
		r.dropped++
		return
	}
	r.keep(r.log.add(in))
}

// poll reads the focus without an input: the recording's clock calls it
// every frame, so a focus change is written though nothing is pressed.
func (r *inputRecorder) poll(at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.check(at)
}

func (r *inputRecorder) check(at time.Time) {
	fg := r.focused()
	r.checked = at
	if r.known && fg == r.fg {
		return
	}
	first := !r.known
	r.known, r.fg = true, fg
	if !fg {
		r.keep(r.log.releaseAll(at, SynthFocus))
		r.keep(r.log.focus(at, false))
		return
	}
	r.keep(r.log.focus(at, true))
	if r.keysDown == nil {
		return
	}
	synth := SynthFocus
	if first {
		synth = SynthStart
	}
	for _, in := range r.keysDown() {
		in.At, in.Down = at, true
		r.keep(r.log.key(in, synth))
	}
}

func (r *inputRecorder) keep(err error) {
	if err != nil && r.err == nil {
		r.err = err
	}
}

// flush writes the buffered events to the file: a recording killed hard
// loses at most the last flush interval.
func (r *inputRecorder) flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keep(r.log.w.Flush())
}

// close ends the log at at: the keys still held are written released
// (Synth "end").
func (r *inputRecorder) close(at time.Time) (events, absolute, dropped, unmatched int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keep(r.log.close(at))
	return r.log.n, r.absolute, r.dropped, r.log.unmatched, r.err
}
