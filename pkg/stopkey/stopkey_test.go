package stopkey

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWatchFollowsItsParentAndReleases(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	ctx, release := Watch(parent, func(string) {})
	if ctx.Err() != nil {
		t.Fatal("cancelled before anything happened")
	}
	cancel()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("the parent's cancel did not reach the run's context")
	}
	if errors.Is(context.Cause(ctx), ErrStopped) {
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

func TestPressCancelsWithErrStopped(t *testing.T) {
	defer func(r func(func()) (func(), error)) { register = r }(register)
	var press func()
	register = func(pressed func()) (func(), error) { press = pressed; return func() {}, nil }
	ctx, release := Watch(context.Background(), nil)
	defer release()
	press()
	if !errors.Is(context.Cause(ctx), ErrStopped) {
		t.Fatalf("cause %v", context.Cause(ctx))
	}
}

func TestAHotkeyThatCannotRegisterIsANoteNotAFailure(t *testing.T) {
	defer func(r func(func()) (func(), error)) { register = r }(register)
	register = func(func()) (func(), error) { return func() {}, errors.New("taken") }
	var notes []string
	ctx, release := Watch(context.Background(), func(s string) { notes = append(notes, s) })
	defer release()
	if ctx.Err() != nil || len(notes) != 1 {
		t.Fatalf("err %v notes %v", ctx.Err(), notes)
	}
}
