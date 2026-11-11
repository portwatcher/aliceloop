package win32

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// parentLedger is the run's own account of the input it asked the elevated
// helper to hold: the keys of key_down and of a hold in flight, the button
// of a tap or drag in flight, the text being typed. The helper keeps the
// authoritative ledger and releases it whenever its session ends; this one
// is for when the helper cannot, because it crashed or was terminated
// (a stalled helper reaped after Close, a person or an anti-cheat ending
// the process). Interception input is device-level, so the run's
// unelevated process can send the key-ups itself.
//
// It errs towards releasing too much: an entry goes only when the helper
// acknowledged its release (a successful key_up or finished hold, or a
// clean cancellation ACK). A key-up for a key that is not down does
// nothing a game notices; a key left down walks the character off a cliff.
type parentLedger struct {
	mu      sync.Mutex
	keys    map[string]bool
	pointer bool
	text    string
}

// begin notes what a request may press before it is sent.
func (l *parentLedger) begin(r controllerRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch r.Operation {
	case "key", "key_down":
		if l.keys == nil {
			l.keys = map[string]bool{}
		}
		l.keys[strings.ToUpper(r.Key)] = true
	case "tap", "swipe":
		l.pointer = true
	case "text":
		l.text += r.Text
	}
}

// settle notes a response the helper gave without error: what that
// request pressed is up again (a key_down's key stays down).
func (l *parentLedger) settle(r controllerRequest) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch r.Operation {
	case "key", "key_up":
		delete(l.keys, strings.ToUpper(r.Key))
	case "tap", "swipe":
		l.pointer = false
	case "text":
		l.text = ""
	}
}

// clear notes the helper's acknowledged release of everything.
func (l *parentLedger) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	clear(l.keys)
	l.pointer, l.text = false, ""
}

// orphaned is what the ledger holds: the keys (a text's own keys and
// SHIFT included) and whether the left button may be down.
func (l *parentLedger) orphaned() (keys []string, pointer bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	set := map[string]bool{}
	for k := range l.keys {
		set[k] = true
	}
	if l.text != "" {
		set["SHIFT"] = true
		for _, c := range strings.ToUpper(l.text) {
			if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				set[string(c)] = true
			} else if c == ' ' {
				set["SPACE"] = true
			}
		}
	}
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys, l.pointer
}

// orphanRelease sends the key-ups of input the helper left behind; the
// Windows build sends them through an Interception connection of the
// run's own process.
type orphanRelease func(keys []string, pointer bool) error

// releaseOrphaned releases what the ledger holds through the run's own
// path, once the helper is gone without having released it. The outcome
// is kept for Close to report.
func (d *elevatedController) releaseOrphaned() {
	keys, pointer := d.ledger.orphaned()
	if len(keys) == 0 && !pointer {
		return
	}
	var err error
	if d.orphanRelease == nil {
		err = fmt.Errorf("no way to release %s from the run's process", strings.Join(keys, ", "))
	} else if err = d.orphanRelease(keys, pointer); err == nil {
		d.ledger.clear()
	}
	if err != nil {
		err = fmt.Errorf("the elevated helper ended with input down (%s): its release failed: %w", strings.Join(keys, ", "), err)
	}
	d.orphanMu.Lock()
	d.orphanErr = errors.Join(d.orphanErr, err)
	d.orphanMu.Unlock()
}

// helperExited is called when the helper process ends. Before the run
// closed the session it died on its own, its releases never ran: the
// run releases what it believes is down.
func (d *elevatedController) helperExited() {
	if !d.closed.Load() {
		d.releaseOrphaned()
	}
}
