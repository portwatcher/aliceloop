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

func TestPollFiresOnceOnAPressAfterARelease(t *testing.T) {
	defer func(d func(Key) bool) { down = d }(down)
	// Down at the start (held from before the run), released, pressed.
	states := []bool{true, true, false, false, true, true}
	var i atomic.Int32
	down = func(Key) bool {
		n := int(i.Add(1)) - 1
		if n >= len(states) {
			return false
		}
		return states[n]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	presses := 0
	Poll(ctx, Key{Name: "Pause", VK: 0x13}, func() { presses++ })
	if presses != 1 || int(i.Load()) != 5 {
		t.Fatalf("presses %d after %d reads", presses, i.Load())
	}
	Poll(ctx, Key{}, func() { t.Fatal("an off key pressed") })
}
