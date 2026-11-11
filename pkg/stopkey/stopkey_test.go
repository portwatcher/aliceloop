package stopkey

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseReadsKeysAndRefusesTheRest(t *testing.T) {
	for spec, want := range map[string]Key{
		"":                   {Name: "Pause", VK: 0x13},
		"pause":              {Name: "pause", VK: 0x13},
		"Ctrl+Alt+End":       {Name: "Ctrl+Alt+End", Modifiers: ModControl | ModAlt, VK: 0x23},
		"ctrl + shift + f12": {Name: "ctrl + shift + f12", Modifiers: ModControl | ModShift, VK: 0x7B},
		"Win+Q":              {Name: "Win+Q", Modifiers: ModWin, VK: 'Q'},
		"off":                {},
	} {
		got, err := Parse(spec)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", spec, got, err)
		}
	}
	for _, bad := range []string{"Hyper+P", "Ctrl+", "F25", "F01", "Ctrl+Mouse4"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestWatchFollowsItsParentAndReleases(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	k, _ := Parse("")
	ctx, release := Watch(parent, k, func(string) {})
	if ctx.Err() != nil {
		t.Fatal("cancelled before anything happened")
	}
	cancel()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("the parent's cancel did not reach the run's context")
	}
	if IsStopped(context.Cause(ctx)) {
		t.Fatal("a parent's cancel is not the hotkey")
	}
	done := make(chan struct{})
	go func() { release(); release(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("release did not return")
	}
}

func TestPressCancelsWithStopped(t *testing.T) {
	defer func(r func(Key, func()) (func(), error)) { register = r }(register)
	var press func()
	register = func(_ Key, pressed func()) (func(), error) { press = pressed; return func() {}, nil }
	ctx, release := Watch(context.Background(), Key{Name: "Pause", VK: 0x13}, nil)
	defer release()
	press()
	if cause := context.Cause(ctx); !IsStopped(cause) || cause.Error() != "stopped by the Pause hotkey" {
		t.Fatalf("cause %v", cause)
	}
}

func TestOffAndUnavailableKeysLeaveTheRunAlone(t *testing.T) {
	defer func(r func(Key, func()) (func(), error)) { register = r }(register)
	registered := 0
	register = func(Key, func()) (func(), error) { registered++; return func() {}, errors.New("taken") }
	var notes []string
	ctx, release := Watch(context.Background(), Key{}, func(s string) { notes = append(notes, s) })
	release()
	if registered != 0 || len(notes) != 0 || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("off: registered %d notes %v", registered, notes)
	}
	ctx, release = Watch(context.Background(), Key{Name: "Pause", VK: 0x13}, func(s string) { notes = append(notes, s) })
	defer release()
	if ctx.Err() != nil || len(notes) != 1 {
		t.Fatalf("unavailable: err %v notes %v", ctx.Err(), notes)
	}
}

// pollWith runs Poll over states, one per read (then nothing), and
// returns the presses and the reads it made.
func pollWith(t *testing.T, k Key, states []state) (presses, reads int) {
	t.Helper()
	defer func(r func(Key) state) { read = r }(read)
	var i atomic.Int32
	read = func(Key) state {
		n := int(i.Add(1)) - 1
		if n >= len(states) {
			return state{}
		}
		return states[n]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	Poll(ctx, k, func() { presses++ })
	return presses, int(i.Load())
}

func TestPollLatchesAPressAHeldKeyAndAShortTap(t *testing.T) {
	pause := Key{Name: "Pause", VK: 0x13}
	// Pressed after a few idle reads.
	if p, n := pollWith(t, pause, []state{{}, {}, {down: true}, {down: true}}); p != 1 || n != 3 {
		t.Fatalf("a press: %d presses after %d reads", p, n)
	}
	// Held while the helper started: a stop, not a key to wait out.
	if p, n := pollWith(t, pause, []state{{down: true}}); p != 1 || n != 1 {
		t.Fatalf("held at the start: %d presses after %d reads", p, n)
	}
	// Tapped between two reads: only the "pressed since" bit saw it.
	if p, n := pollWith(t, pause, []state{{}, {pressed: true}}); p != 1 || n != 2 {
		t.Fatalf("a short tap: %d presses after %d reads", p, n)
	}
	// Pressed while the helper was starting (before its first read).
	if p, _ := pollWith(t, pause, []state{{pressed: true}}); p != 1 {
		t.Fatalf("a press before the first read: %d presses", p)
	}
	if p, _ := pollWith(t, pause, nil); p != 0 {
		t.Fatal("no press fired")
	}
	if p, n := pollWith(t, Key{}, []state{{down: true}}); p != 0 || n != 0 {
		t.Fatal("an off key pressed")
	}
}

// The hotkey fires whatever further modifiers a recipe holds; a chord
// still needs its own. Ctrl+Pause arrives as VK_CANCEL.
func TestCombosRegisterTheKeyUnderEveryFurtherModifier(t *testing.T) {
	has := func(cs []combo, c combo) bool {
		for _, x := range cs {
			if x == c {
				return true
			}
		}
		return false
	}
	pause, _ := Parse("Pause")
	cs := pause.combos()
	if cs[0] != (combo{0, vkPause}) || len(cs) != 16+8 {
		t.Fatalf("Pause: %d combos, first %+v", len(cs), cs[0])
	}
	for _, c := range []combo{{ModShift, vkPause}, {ModAlt | ModShift, vkPause}, {ModControl, vkCancel}, {ModControl | ModShift, vkCancel}} {
		if !has(cs, c) {
			t.Errorf("Pause lacks %+v", c)
		}
	}
	chord, _ := Parse("Ctrl+Alt+End")
	cs = chord.combos()
	if cs[0] != (combo{ModControl | ModAlt, 0x23}) || len(cs) != 4 {
		t.Fatalf("Ctrl+Alt+End: %+v", cs)
	}
	for _, c := range cs {
		if c.Modifiers&(ModControl|ModAlt) != ModControl|ModAlt || c.VK != 0x23 {
			t.Errorf("Ctrl+Alt+End registered without its chord: %+v", c)
		}
	}
	if !has(cs, combo{ModControl | ModAlt | ModShift | ModWin, 0x23}) {
		t.Error("Ctrl+Alt+End with Shift and Win held")
	}
	if (Key{}).combos() != nil {
		t.Error("an off key registers")
	}
	if v := pause.vks(); len(v) != 2 || v[1] != vkCancel {
		t.Errorf("Pause polls %v", v)
	}
	if v := chord.vks(); len(v) != 1 || v[0] != 0x23 {
		t.Errorf("End polls %v", v)
	}
}
