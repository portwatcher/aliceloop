// Package stopkey is a run's emergency stop at the keyboard: a system-wide
// hotkey that cancels the run the way Ctrl-C does in its terminal, so the
// player at the game can end it without switching windows. Cancelling the
// run's context stops Maa's tasker and releases every key and button the
// driver holds (contract N3).
package stopkey

import (
	"context"
	"errors"
)

// Hotkey is the stop chord, Ctrl+Shift+F12: no game binding seen so far
// uses it (Aion 2's quick slots are F1–F8), and the run's own inputs never
// send it.
const Hotkey = "Ctrl+Shift+F12"

// register is watch, replaced by tests.
var register = watch

// ErrStopped is the cause of a run's context the hotkey cancelled.
var ErrStopped = errors.New("stopped by the " + Hotkey + " hotkey")

// Watch returns a context that is cancelled with ErrStopped when the
// hotkey is pressed anywhere on the desktop, and a release that stops
// watching; it must be called. Where no hotkey can be registered (another
// program holds it, or the platform has none) the context only follows
// ctx, and note, when not nil, says why.
func Watch(ctx context.Context, note func(string)) (context.Context, func()) {
	wctx, cancel := context.WithCancelCause(ctx)
	stop, err := register(func() { cancel(ErrStopped) })
	if err != nil && note != nil {
		note("stop hotkey " + Hotkey + " unavailable: " + err.Error())
	}
	return wctx, func() {
		stop()
		cancel(nil)
	}
}
