package win32

import (
	"context"
	"sync"
	"testing"
	"time"
)

// recorder counts what a glider sends.
type recorder struct {
	mu      sync.Mutex
	x, y, n int
}

func (r *recorder) send(dx, dy int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.x, r.y, r.n = r.x+dx, r.y+dy, r.n+1
	return nil
}

func (r *recorder) sum() (int, int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.x, r.y, r.n
}

// A glide moves the mouse by exactly its amount, in many small moves over
// its time rather than at once; two glides at once add up.
func TestGlideSpreadsAMoveOverItsTime(t *testing.T) {
	r := &recorder{}
	g := newGlider(r.send)
	if err := g.add(300, -90, 80*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := g.add(17, 3, 40*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if x, _, _ := r.sum(); x <= 0 || x >= 317 {
		t.Fatalf("after 30 ms of an 80 ms glide %d of 317 moved: not spread", x)
	}
	time.Sleep(150 * time.Millisecond)
	x, y, n := r.sum()
	if x != 317 || y != -87 {
		t.Fatalf("moved %d, %d, want 317, -87", x, y)
	}
	if n < 5 {
		t.Fatalf("%d moves: not spread over the glide's time", n)
	}
}

// The stop key drops what is left and refuses later glides.
func TestGlideStops(t *testing.T) {
	r := &recorder{}
	g := newGlider(r.send)
	if err := g.add(1000, 0, 150*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	g.stop()
	time.Sleep(30 * time.Millisecond)
	x, _, _ := r.sum()
	time.Sleep(60 * time.Millisecond)
	if after, _, _ := r.sum(); after != x || x >= 1000 {
		t.Fatalf("moved %d then %d after the stop", x, after)
	}
	if err := g.add(10, 0, 20*time.Millisecond); err == nil {
		t.Fatal("a glide after the stop was taken")
	}
}

// While the pipe is busy (a capture) the run's moves do not wait: they add
// up and go as one glide over the time they built up in.
func TestMoverDoesNotWaitForThePipe(t *testing.T) {
	type glide struct {
		dx, dy int
		dur    time.Duration
	}
	var mu sync.Mutex
	var sent []glide
	busy := make(chan struct{})
	m := &mover{send: func(_ context.Context, dx, dy int, dur time.Duration) error {
		<-busy
		mu.Lock()
		sent = append(sent, glide{dx, dy, dur})
		mu.Unlock()
		return nil
	}}
	start := time.Now()
	for range 10 {
		if err := m.move(3, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if took := time.Since(start); took > 150*time.Millisecond {
		t.Fatalf("ten moves took %v with the pipe busy", took)
	}
	close(busy)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	x, y := 0, 0
	for _, g := range sent {
		x, y = x+g.dx, y+g.dy
	}
	if x != 30 || y != 10 || len(sent) < 2 {
		t.Fatalf("glides %+v: want all of 30, 10 sent, the first alone and the rest together", sent)
	}
	if last := sent[len(sent)-1]; last.dur < 30*time.Millisecond {
		t.Fatalf("the moves added up while the pipe was busy went over %v, want the time they built up in", last.dur)
	}
}

// The helper takes a glide as an input operation: refused after the stop
// key, as a mouse move is.
func TestGlideIsAnInputOperation(t *testing.T) {
	if !controllerInputOperation("glide") {
		t.Fatal("a glide is not refused after the stop key")
	}
}
