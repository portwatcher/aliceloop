package fight

import (
	"context"
	"image"
	"sync"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// pad records what a fight sends.
type pad struct {
	mu     sync.Mutex
	down   map[string]bool
	events []string
	moved  int
}

func (p *pad) Capture(ctx context.Context) (image.Image, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(5 * time.Millisecond):
	}
	return image.NewRGBA(image.Rect(0, 0, 2, 2)), nil
}

func (p *pad) Move(_ context.Context, dx, _ int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.moved += dx
	return nil
}

func (p *pad) Key(_ context.Context, key string, down bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down == nil {
		p.down = map[string]bool{}
	}
	if down {
		p.events = append(p.events, "+"+key)
		p.down[key] = true
	} else {
		p.events = append(p.events, "-"+key)
		delete(p.down, key)
	}
	return nil
}

func (p *pad) stillDown() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for k := range p.down {
		out = append(out, k)
	}
	return out
}

func (p *pad) count(event string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.events {
		if e == event {
			n++
		}
	}
	return n
}

// calm is a screen with nothing to fight.
type calm struct{}

func (calm) Holds(role string) state.Tri {
	return state.False
}
func (calm) Number(string) (float64, time.Time, bool)     { return 0, time.Time{}, false }
func (calm) Bearing() (float64, float64, time.Time, bool) { return 0, 0, time.Time{}, false }
func calmFacts(time.Time) Facts                           { return calm{} }
func quick(p Profile) Profile                             { p.Timing.TryMS, p.Timing.PauseMS = 40, 10; return p }
func perceived(n *int, mu *sync.Mutex) func(context.Context, image.Image, time.Time) error {
	return func(context.Context, image.Image, time.Time) error {
		mu.Lock()
		*n++
		mu.Unlock()
		return nil
	}
}

// A fight with nothing to fight tries by attacking, a few times, and ends
// with every key up.
func TestRunHoldsAndReleasesTheRotation(t *testing.T) {
	e := engine(t, quick(melee()))
	io := &pad{}
	var frames int
	var mu sync.Mutex
	res, err := Run(context.Background(), e, io, RunOptions{Facts: calmFacts, Perceive: perceived(&frames, &mu), Tick: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	want(t, res, OutcomeNoFight, CodeNoTarget)
	if n := io.count("+F10"); n != 3 || io.count("-F10") != 3 {
		t.Errorf("the rotation went down %d times and up %d, want three tries", n, io.count("-F10"))
	}
	if left := io.stillDown(); len(left) > 0 {
		t.Errorf("keys left down: %v", left)
	}
	mu.Lock()
	defer mu.Unlock()
	if frames == 0 {
		t.Error("no frame was perceived")
	}
}

// Cut off from outside, the fight lets every key go.
func TestRunReleasesKeysWhenStopped(t *testing.T) {
	p := melee()
	p.Timing.TryMS = 60000 // the rotation stays held
	e := engine(t, p)
	io := &pad{}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	res, err := Run(ctx, e, io, RunOptions{Facts: calmFacts, Tick: time.Millisecond})
	if err == nil || res.Outcome != OutcomeStopped {
		t.Fatalf("result %+v error %v, want stopped with the context's error", res, err)
	}
	if io.count("+F10") != 1 || io.count("-F10") != 1 {
		t.Errorf("events %v, want the rotation down once and up once", io.events)
	}

	e = engine(t, p)
	io = &pad{}
	stop := time.Now().Add(40 * time.Millisecond)
	res, err = Run(context.Background(), e, io, RunOptions{Facts: calmFacts, Tick: time.Millisecond,
		Stop: func() bool { return time.Now().After(stop) }})
	if err != nil || res.Outcome != OutcomeStopped {
		t.Fatalf("the operator's stop: %+v, %v", res, err)
	}
	if left := io.stillDown(); len(left) > 0 {
		t.Errorf("keys left down after a stop: %v", left)
	}
}

// A tapped key is let go after its hold, and pressed again for the next try.
func TestRunLetsATapGoAfterItsHold(t *testing.T) {
	p := melee()
	p.Acquire = Acquire{Kind: AcquireKey, Key: "TAB", Tries: 2}
	p.Timing.SelectEveryMS = 120 // longer than a tap is held
	e := engine(t, p)
	io := &pad{}
	res, err := Run(context.Background(), e, io, RunOptions{Facts: calmFacts, Tick: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	want(t, res, OutcomeNoFight, CodeNoTarget)
	if io.count("+TAB") != 2 || io.count("-TAB") != 2 {
		t.Errorf("events %v, want two taps of the select key, each let go", io.events)
	}
}

// slowPad captures as slowly as a 2560x1440 window does live.
type slowPad struct{ *pad }

func (p slowPad) Capture(ctx context.Context) (image.Image, error) {
	time.Sleep(40 * time.Millisecond)
	return p.pad.Capture(ctx)
}

// A frame is stamped as its capture starts, not as it ends (live,
// 2026-11-20: a capture took 45 ms, and the frames looked that much newer
// than the screen they showed).
func TestAFrameIsStampedAsItsCaptureStarts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var late []time.Duration
	_, _ = Run(ctx, engine(t, quick(melee())), slowPad{&pad{}}, RunOptions{Facts: calmFacts, Tick: time.Millisecond,
		Perceive: func(_ context.Context, _ image.Image, at time.Time) error {
			mu.Lock()
			defer mu.Unlock()
			late = append(late, time.Since(at))
			return nil
		}})
	mu.Lock()
	defer mu.Unlock()
	if len(late) == 0 {
		t.Fatal("no frame was perceived")
	}
	for _, d := range late {
		if d < 40*time.Millisecond {
			t.Fatalf("a frame came %v after its stamp, want the capture's 40 ms at least", d)
		}
	}
}
