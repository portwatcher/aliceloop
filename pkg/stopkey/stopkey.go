// Package stopkey is a run's emergency stop at the keyboard: a system-wide
// hotkey that cancels the run the way Ctrl-C does in its terminal, so the
// player at the game can end it without switching windows. Cancelling the
// run's context stops Maa's tasker and releases every key and button the
// driver holds (contract N3).
package stopkey

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Default is the stop key when config.yaml's stop_hotkey is empty: Pause,
// which games leave alone. Ctrl+Shift+F12, the first choice, is Aion 2's
// immersion mode (2026-11-03). A registered hotkey reaches no other
// program, the game included.
const Default = "Pause"

// Key is a parsed stop_hotkey: Windows hotkey modifiers and a virtual-key
// code. The zero Key is "off".
type Key struct {
	Name      string
	Modifiers uint32
	VK        uint32
}

// Modifier bits of RegisterHotKey.
const (
	ModAlt     = 0x0001
	ModControl = 0x0002
	ModShift   = 0x0004
	ModWin     = 0x0008
)

var modifiers = map[string]uint32{"ctrl": ModControl, "control": ModControl, "alt": ModAlt, "shift": ModShift, "win": ModWin}

var named = map[string]uint32{"pause": 0x13, "break": 0x13, "scrolllock": 0x91, "insert": 0x2D, "delete": 0x2E, "home": 0x24, "end": 0x23,
	"pageup": 0x21, "pagedown": 0x22, "backspace": 0x08, "tab": 0x09, "enter": 0x0D, "esc": 0x1B, "space": 0x20}

// Parse reads a stop_hotkey such as "Pause", "Ctrl+Alt+End" or "off":
// modifiers (Ctrl, Alt, Shift, Win) and one key (a letter, a digit, F1–F24
// or a named key), case and spaces aside. Empty is Default.
func Parse(spec string) (Key, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		s = Default
	}
	if strings.EqualFold(s, "off") {
		return Key{}, nil
	}
	k := Key{Name: s}
	parts := strings.Split(s, "+")
	for i, p := range parts {
		p = strings.ToLower(strings.TrimSpace(p))
		if i < len(parts)-1 {
			m, ok := modifiers[p]
			if !ok {
				return Key{}, fmt.Errorf("stop_hotkey %q: %q is not Ctrl, Alt, Shift or Win", spec, p)
			}
			k.Modifiers |= m
			continue
		}
		switch {
		case named[p] != 0:
			k.VK = named[p]
		case len(p) == 1 && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= '0' && p[0] <= '9'):
			k.VK = uint32(strings.ToUpper(p)[0])
		case len(p) >= 2 && p[0] == 'f':
			var n int
			if _, err := fmt.Sscanf(p[1:], "%d", &n); err != nil || n < 1 || n > 24 || fmt.Sprint(n) != p[1:] {
				return Key{}, fmt.Errorf("stop_hotkey %q: unknown key %q", spec, p)
			}
			k.VK = uint32(0x70 + n - 1)
		default:
			return Key{}, fmt.Errorf("stop_hotkey %q: unknown key %q", spec, p)
		}
	}
	return k, nil
}

// Off reports whether the key turns the hotkey off.
func (k Key) Off() bool { return k.VK == 0 }

// register is watch, replaced by tests.
var register = watch

// Stopped is the cause of a run's context the hotkey cancelled.
type Stopped struct{ Key string }

func (s Stopped) Error() string { return "stopped by the " + s.Key + " hotkey" }

// IsStopped reports whether err is or wraps a Stopped.
func IsStopped(err error) bool {
	var s Stopped
	return errors.As(err, &s)
}

// Watch returns a context that is cancelled with Stopped when the key is
// pressed anywhere on the desktop, and a release that stops watching; it
// must be called. With the key off, or where it cannot be registered
// (another program holds it, or the platform has none), the context only
// follows ctx, and note, when not nil, says why.
func Watch(ctx context.Context, k Key, note func(string)) (context.Context, func()) {
	wctx, cancel := context.WithCancelCause(ctx)
	if k.Off() {
		return wctx, func() { cancel(nil) }
	}
	stop, err := register(k, func() { cancel(Stopped{k.Name}) })
	if err != nil && note != nil {
		note("stop hotkey " + k.Name + " unavailable: " + err.Error())
	}
	return wctx, func() {
		stop()
		cancel(nil)
	}
}

// Virtual keys: Pause, and what Pause sends while Ctrl is down (the
// keyboard sends Break, VK_CANCEL, for Ctrl+Pause).
const (
	vkPause  = 0x13
	vkCancel = 0x03
)

// combo is one system-wide hotkey registration: modifiers and a key.
type combo struct{ Modifiers, VK uint32 }

// combos are the registrations under which k fires. A registered hotkey
// matches only its exact modifiers: Pause alone would not fire while a
// recipe holds Shift or Ctrl, so k is registered with every set of further
// modifiers too (a chord such as Ctrl+Alt+End still needs Ctrl and Alt).
// Pause with Ctrl down arrives as VK_CANCEL, registered as well. The first
// is k itself.
func (k Key) combos() []combo {
	if k.Off() {
		return nil
	}
	var out []combo
	free := uint32(ModAlt|ModControl|ModShift|ModWin) &^ k.Modifiers
	for extra := uint32(0); extra <= free; extra++ {
		if extra&^free != 0 {
			continue
		}
		mods := k.Modifiers | extra
		out = append(out, combo{mods, k.VK})
		if k.VK == vkPause && mods&ModControl != 0 {
			out = append(out, combo{mods, vkCancel})
		}
	}
	return out
}

// vks are the virtual keys whose state counts as k's when polled.
func (k Key) vks() []uint32 {
	if k.VK == vkPause {
		return []uint32{vkPause, vkCancel}
	}
	return []uint32{k.VK}
}

// state is one read of a key: down now (with its modifiers), and pressed
// since the previous read (GetAsyncKeyState's low bit), so a tap shorter
// than the poll still counts.
type state struct{ down, pressed bool }

// pollEvery is how often Poll reads the key's state.
const pollEvery = 10 * time.Millisecond

// read is pollState, replaced by tests.
var read = pollState

// Prime reads k once and forgets the answer: the next process to read it
// sees only presses from now on (best effort; Windows does not promise
// whose read clears "pressed since the last read"). The run calls it just
// before it starts the elevated helper.
func Prime(k Key) {
	if !k.Off() {
		read(k)
	}
}

// Poll calls pressed once when k is pressed, reading the key's state every
// 10 ms until ctx ends: for a process that must not register the hotkey,
// the elevated helper of an elevated game, which is the only process that
// sees the key while that game is in the foreground (UIPI, measured
// 2026-11-03 with Aion 2). The stop latches: a key already down at the
// first read, or pressed since the last read (a tap between two reads, a
// press while the helper was starting), counts at once. A stop key is
// pressed to stop; one that was held or pressed while the helper started
// is a stop, not a key to wait out.
func Poll(ctx context.Context, k Key, pressed func()) {
	if k.Off() {
		return
	}
	if s := read(k); s.down || s.pressed {
		pressed()
		return
	}
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s := read(k); s.down || s.pressed {
				pressed()
				return
			}
		}
	}
}
