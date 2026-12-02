package win32

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

type orphanCalls struct {
	keys    [][]string
	pointer []bool
	err     error
}

func (o *orphanCalls) release(keys []string, pointer bool) error {
	o.keys, o.pointer = append(o.keys, keys), append(o.pointer, pointer)
	return o.err
}

// A helper that dies on its own leaves what it held to the run, which
// releases exactly the keys it believes are down: a key_down not yet
// released, not one whose key_up the helper acknowledged.
func TestTheRunReleasesWhatADeadHelperHeld(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	calls := &orphanCalls{}
	r.orphanRelease = calls.release
	ctx := context.Background()
	for _, k := range []string{"W", "shift"} {
		if err := r.KeyDown(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.KeyUp(ctx, "SHIFT"); err != nil {
		t.Fatal(err)
	}
	r.helperExited()
	if !reflect.DeepEqual(calls.keys, [][]string{{"W"}}) || calls.pointer[0] {
		t.Fatalf("released %v pointer %v", calls.keys, calls.pointer)
	}
	r.helperExited() // released once: the ledger is empty now
	if len(calls.keys) != 1 {
		t.Fatalf("released twice: %v", calls.keys)
	}
}

// After the run closed the session, the helper's exit is its own
// release; a helper reaped by force is not, and its failure is reported.
func TestTheRunReleasesOnlyForAHelperThatCouldNot(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	calls := &orphanCalls{err: errors.New("no Interception device")}
	r.orphanRelease = calls.release
	if err := r.KeyDown(context.Background(), "W"); err != nil {
		t.Fatal(err)
	}
	r.reap = func() bool { return true } // stalled, terminated
	err := r.Close()
	if len(calls.keys) != 1 || err == nil || !strings.Contains(err.Error(), "W") || !strings.Contains(err.Error(), "no Interception device") {
		t.Fatalf("released %v, close %v", calls.keys, err)
	}
	r.helperExited()
	if len(calls.keys) != 1 {
		t.Fatal("the exit after Close released again")
	}
}

// A tap, a drag and text in flight are in the ledger until answered.
func TestTheLedgerKeepsInputInFlight(t *testing.T) {
	var l parentLedger
	l.begin(controllerRequest{Operation: "swipe"})
	l.begin(controllerRequest{Operation: "text", Text: "ab 1"})
	l.begin(controllerRequest{Operation: "key", Key: "e"})
	keys, pointer := l.orphaned()
	if !reflect.DeepEqual(keys, []string{"1", "A", "B", "E", "SHIFT", "SPACE"}) || !pointer {
		t.Fatalf("%v %v", keys, pointer)
	}
	l.settle(controllerRequest{Operation: "swipe"})
	l.settle(controllerRequest{Operation: "text"})
	l.settle(controllerRequest{Operation: "key", Key: "E"})
	if keys, pointer := l.orphaned(); len(keys) != 0 || pointer {
		t.Fatalf("settled input kept: %v %v", keys, pointer)
	}
}

// A key-up is delivered though its caller's context has ended.
func TestKeyUpIsDeliveredWithAnEndedContext(t *testing.T) {
	d := newCancelController()
	r, _ := cancelTestSession(t, d)
	if err := r.KeyDown(context.Background(), "W"); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.KeyUp(ended, "W"); err != nil {
		t.Fatal(err)
	}
	if d.heldCount() != 0 {
		t.Fatal("W still down")
	}
}
