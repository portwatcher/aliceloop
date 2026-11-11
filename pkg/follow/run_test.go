package follow

import (
	"context"
	"errors"
	"image"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// liveGame runs the test game in real time behind follow.IO: it advances to
// the wall clock on every call, captures every 30 ms and localizes at once.
type liveGame struct {
	mu      sync.Mutex
	g       *game
	start   time.Time
	last    time.Time
	held    map[string]bool
	inside  atomic.Int32 // calls in progress, to catch overlaps
	overlap atomic.Bool
}

func newLiveGame(speed float64) *liveGame {
	g := &game{yawPx: 5, pitchPx: 6, arm: 4, speed: speed, rng: rand.New(rand.NewSource(1)), blind: [2]float64{1e9, 1e9}}
	g.pos = path(0, false)
	g.yaw, g.pitch = 20, -5
	now := time.Now()
	return &liveGame{g: g, start: now, last: now, held: map[string]bool{}}
}

func (l *liveGame) enter() func() {
	if l.inside.Add(1) > 1 {
		l.overlap.Store(true)
	}
	return func() { l.inside.Add(-1) }
}

func (l *liveGame) advance() {
	now := time.Now()
	for ; l.last.Before(now); l.last = l.last.Add(5 * time.Millisecond) {
		l.g.forward = l.held["W"]
		l.g.sprint = l.held["SHIFT"]
		l.g.step(l.last, 0.005)
	}
}

func (l *liveGame) Capture(ctx context.Context) (image.Image, error) {
	defer l.enter()()
	time.Sleep(30 * time.Millisecond)
	return image.NewRGBA(image.Rect(0, 0, 1, 1)), ctx.Err()
}

func (l *liveGame) Locate(context.Context, image.Image) (map3d.Fix, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advance()
	return l.g.fix(time.Since(l.start).Seconds()), nil
}

func (l *liveGame) Move(_ context.Context, dx, dy int) error {
	defer l.enter()()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advance()
	l.g.pending = append(l.g.pending, pendingMove{at: time.Now(), dx: dx, dy: dy})
	return nil
}

func (l *liveGame) Key(_ context.Context, key string, down bool) error {
	defer l.enter()()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.advance()
	l.held[key] = down
	return nil
}

func (l *liveGame) anyHeld() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, d := range l.held {
		if d {
			return true
		}
	}
	return false
}

func newRunFollower(t *testing.T, p Params) *Follower {
	t.Helper()
	tr, err := NewTrack(teach(false), nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	f, err := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, p)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRunArrivesAndLetsGoOfTheKeys(t *testing.T) {
	for _, serial := range []bool{false, true} {
		lg := newLiveGame(12)
		f := newRunFollower(t, Params{SprintS: 1, SprintRestS: 1})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		res, err := Run(ctx, f, lg, RunOptions{Forward: "W", Sprint: "SHIFT", Serial: serial})
		cancel()
		if err != nil || !res.Arrived || res.Located < 10 {
			t.Fatalf("serial %v: %+v, %v", serial, res, err)
		}
		if lg.anyHeld() {
			t.Fatalf("serial %v: a key is still down: %v", serial, lg.held)
		}
		if serial && lg.overlap.Load() {
			t.Fatal("serial: a capture overlapped an input")
		}
	}
}

func TestRunHandlesAFightAndGoesOnFromWhereItLeftTheActor(t *testing.T) {
	lg := newLiveGame(12)
	f := newRunFollower(t, Params{})
	start := time.Now()
	var fired atomic.Bool
	var heldDuring bool
	res, err := Run(context.Background(), f, lg, RunOptions{Forward: "W",
		Interrupt: func(context.Context, image.Image) (string, error) {
			if time.Since(start) > 700*time.Millisecond && !fired.Swap(true) {
				return "Popup.Close", nil
			}
			return "", nil
		},
		Handle: func(context.Context, string) error {
			heldDuring = lg.anyHeld()
			// a fight: two seconds, the actor pushed 12 units aside and turned
			lg.mu.Lock()
			lg.g.pos[0] += 12
			lg.g.yaw += 120
			lg.mu.Unlock()
			time.Sleep(2 * time.Second)
			return nil
		}})
	if err != nil || !res.Arrived || len(res.Interrupts) != 1 || res.Interrupts[0] != "Popup.Close" {
		t.Fatalf("%+v, %v", res, err)
	}
	if heldDuring {
		t.Fatal("the forward key was down while the interrupt was handled")
	}
}

// A signal is reported to the follower when it starts to show, once, not on
// every frame it stays; and with a fix interval the localizer is asked no
// more often than that.
func TestRunReportsASignalOnceAndSpacesTheFixes(t *testing.T) {
	lg := newLiveGame(12)
	tr, _ := NewTrack(teach(false), nil, 0.25)
	f, err := New(tr, Gains{YawPxPerDeg: 5, PitchPxPerDeg: 6}, Params{Signals: []Signal{{Name: "Glow", At: []float64{1915}}}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	var asked, shown atomic.Int32
	res, err := Run(context.Background(), f, lg, RunOptions{Forward: "W", FixInterval: 200 * time.Millisecond,
		Signals: func(context.Context, image.Image) ([]string, error) {
			asked.Add(1)
			if e := time.Since(start); e > 600*time.Millisecond && e < 1400*time.Millisecond { // four or so frames in a row
				shown.Add(1)
				return []string{"Glow"}, nil
			}
			return nil, nil
		},
		Stop: func() bool { return time.Since(start) > 2*time.Second }})
	if err != nil || !res.Stopped {
		t.Fatalf("%+v, %v", res, err)
	}
	if n := asked.Load(); n < 6 || n > 12 || res.Fixes > 12 {
		t.Fatalf("%d frames checked and %d fixes in 2 s at one every 200 ms", n, res.Fixes)
	}
	if shown.Load() < 2 {
		t.Fatalf("the signal showed on %d frames: the test needs it on several", shown.Load())
	}
}

func TestRunStopsWhenTheOperatorDoes(t *testing.T) {
	lg := newLiveGame(12)
	f := newRunFollower(t, Params{})
	start := time.Now()
	res, err := Run(context.Background(), f, lg, RunOptions{Forward: "W",
		Stop: func() bool { return time.Since(start) > 500*time.Millisecond }})
	if err != nil || !res.Stopped || res.Arrived || lg.anyHeld() {
		t.Fatalf("%+v, %v, held %v", res, err, lg.held)
	}
}

func TestRunFailsWhenTheActorMakesNoProgress(t *testing.T) {
	lg := newLiveGame(0) // forward does nothing: walking into a wall
	f := newRunFollower(t, Params{})
	_, err := Run(context.Background(), f, lg, RunOptions{Forward: "W", ProgressTimeout: 500 * time.Millisecond})
	if !errors.Is(err, ErrStuck) || lg.anyHeld() {
		t.Fatalf("%v, held %v", err, lg.held)
	}
}

// expectGame is a live game whose localizer takes the expected route time.
type expectGame struct {
	*liveGame
	ts []float64
}

func (e *expectGame) LocateAt(ctx context.Context, img image.Image, t float64) (map3d.Fix, error) {
	e.ts = append(e.ts, t)
	return e.Locate(ctx, img)
}

// The localizer is told the route time the follower believes it is at,
// once it knows one: the map prefers that pass of a place visited twice.
func TestRunTellsTheLocalizerWhereItExpectsTheFrame(t *testing.T) {
	eg := &expectGame{liveGame: newLiveGame(12)}
	f := newRunFollower(t, Params{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if res, err := Run(ctx, f, eg, RunOptions{Forward: "W"}); err != nil || !res.Arrived {
		t.Fatalf("%+v %v", res, err)
	}
	if len(eg.ts) < 10 || eg.ts[0] != -1 {
		t.Fatalf("expected times %v", eg.ts)
	}
	last := eg.ts[len(eg.ts)-1]
	if last < 1920 || last > 1931 || eg.ts[len(eg.ts)/2] < 1900 {
		t.Fatalf("the expected route time did not follow the actor: %v", eg.ts)
	}
}
