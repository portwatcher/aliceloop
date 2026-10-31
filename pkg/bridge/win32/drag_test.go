package win32

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// Fake only the OS boundary: these tests never move the cursor or press a
// button on the test machine.
func TestMouseDragPressesMovesAndAlwaysReleases(t *testing.T) {
	var log []string
	var waited time.Duration
	failAt := -1
	moves := 0
	d := mouseDrag{
		focus: func() error { log = append(log, "focus"); return nil },
		move: func(x, y int) error {
			moves++
			if moves == failAt {
				return errors.New("cursor refused")
			}
			log = append(log, fmt.Sprintf("move %d,%d", x, y))
			return nil
		},
		button: func(down bool) error { log = append(log, map[bool]string{true: "down", false: "up"}[down]); return nil },
		wait:   func(_ context.Context, d time.Duration) error { waited += d; return nil },
	}
	if err := d.drag(context.Background(), 100, 200, 300, 100, 400); err != nil {
		t.Fatal(err)
	}
	if len(log) != 3+dragSteps+1 || !reflect.DeepEqual(log[:4], []string{"focus", "move 100,200", "down", "move 110,195"}) ||
		log[len(log)-2] != "move 300,100" || log[len(log)-1] != "up" || waited != 400*time.Millisecond {
		t.Fatalf("log %v, waited %v", log, waited)
	}
	// A move that fails mid-drag still releases the button.
	log, moves, failAt = nil, 0, 5
	if err := d.drag(context.Background(), 0, 0, 100, 0, 100); err == nil || log[len(log)-1] != "up" {
		t.Fatalf("failed move: %v %v", err, log)
	}
	// A cancelled drag never presses; one cancelled while waiting releases.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	log, failAt = nil, -1
	if err := d.drag(cancelled, 0, 0, 10, 10, 100); !errors.Is(err, context.Canceled) || len(log) != 0 {
		t.Fatalf("cancelled: %v %v", err, log)
	}
	d.wait = func(context.Context, time.Duration) error { return context.Canceled }
	if err := d.drag(context.Background(), 0, 0, 10, 10, 100); !errors.Is(err, context.Canceled) || log[len(log)-1] != "up" {
		t.Fatalf("cancelled while held: %v %v", err, log)
	}
	if err := d.drag(context.Background(), 0, 0, 1, 1, maxDragMS+1); err == nil {
		t.Fatal("an unbounded drag was accepted")
	}
}

type swipeDriver struct {
	*sim.Driver
	foreground, posted int
}

func (d *swipeDriver) Swipe(context.Context, int, int, int, int, int) error {
	d.posted++
	return nil
}

func (d *swipeDriver) controllerForegroundSwipe(context.Context, int, int, int, int, int) error {
	d.foreground++
	return nil
}

// The elevated helper drags in the foreground only when asked, as it taps.
func TestElevatedSwipeHonoursForeground(t *testing.T) {
	d := &swipeDriver{Driver: sim.New(nil, 4)}
	for _, fg := range []bool{true, false} {
		r := controllerOperation(context.Background(), d, controllerRequest{Operation: "swipe", X: 1, Y: 2, X2: 30, Y2: 40, Milliseconds: 200, Foreground: fg})
		if r.Error != "" {
			t.Fatal(r.Error)
		}
	}
	if d.foreground != 1 || d.posted != 1 {
		t.Fatalf("foreground %d, posted %d", d.foreground, d.posted)
	}
}
