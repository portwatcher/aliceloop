package combat

import (
	"context"
	"image"
	"sync"
	"testing"
	"time"
)

// liveWorld runs the world in real time behind IO.
type liveWorld struct {
	mu    sync.Mutex
	w     *world
	held  map[string]time.Time
	holds map[string][]time.Duration
}

func (l *liveWorld) Capture(ctx context.Context) (image.Image, error) {
	time.Sleep(20 * time.Millisecond)
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.frame(time.Now()), ctx.Err()
}

func (l *liveWorld) Move(_ context.Context, dx, _ int) error {
	l.mu.Lock()
	l.w.yaw += float64(dx) / 5
	l.mu.Unlock()
	return nil
}

func (l *liveWorld) Key(_ context.Context, key string, down bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if down {
		l.held[key] = time.Now()
		switch key {
		case "E":
			l.w.enemyHP -= 0.3
			l.w.strikeReady = time.Now().Add(time.Second)
		case "LMB":
			l.w.enemyHP -= 0.1
		}
		if l.w.enemyHP <= 0 {
			l.w.selected = false
		}
		return nil
	}
	l.holds[key] = append(l.holds[key], time.Since(l.held[key]))
	delete(l.held, key)
	return nil
}

func TestRunFightsAndLetsGoOfEveryKey(t *testing.T) {
	lw := &liveWorld{w: &world{bearing: 15, selected: true, enemyHP: 1, hp: 1}, held: map[string]time.Time{}, holds: map[string][]time.Duration{}}
	s := testSpec()
	s.Skills[2].HoldMS = 80
	f, err := New(s, Params{YawPxPerDeg: 5, EndAfterMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := Run(ctx, f, lw, RunOptions{})
	if err != nil || !res.Last.Done || res.Presses["E"] == 0 || res.Frames < 10 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(lw.held) != 0 {
		t.Fatalf("still down: %v", lw.held)
	}
	for _, d := range lw.holds["LMB"] {
		if d < 70*time.Millisecond || d > 200*time.Millisecond {
			t.Fatalf("LMB held %v, want about 80 ms", d)
		}
	}
}

// A slow check (a recipe's whole state, a second live) does not age the
// frames the fighter acts on: it runs after the fighter saw the frame.
func TestASlowCheckLeavesTheFramesFresh(t *testing.T) {
	lw := &liveWorld{w: &world{bearing: 15, selected: true, enemyHP: 1, hp: 1}, held: map[string]time.Time{}, holds: map[string][]time.Duration{}}
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, EndAfterMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	var oldest time.Duration
	res, err := Run(ctx, f, lw, RunOptions{
		Check: func(context.Context, image.Image) (Checks, error) {
			time.Sleep(300 * time.Millisecond)
			return Checks{}, nil
		},
		OnFrame: func(_ image.Image, _ Features, _ Checks, at time.Time) {
			mu.Lock()
			oldest = max(oldest, time.Since(at))
			mu.Unlock()
		},
	})
	if err != nil || !res.Last.Done || res.Presses["E"] == 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if oldest > 150*time.Millisecond {
		t.Fatalf("the fighter saw a frame %v old", oldest)
	}
}

// Checks once a CheckEveryMS leave the frames between to the fighter's
// aim: a slow check does not slow every frame.
func TestChecksSpacedLeaveFramesBetween(t *testing.T) {
	lw := &liveWorld{w: &world{bearing: 15, selected: true, enemyHP: 1, hp: 1}, held: map[string]time.Time{}, holds: map[string][]time.Duration{}}
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, EndAfterMS: 1000})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	checks := 0
	res, _ := Run(ctx, f, lw, RunOptions{CheckEveryMS: 1000,
		Check: func(context.Context, image.Image) (Checks, error) {
			mu.Lock()
			checks++
			mu.Unlock()
			time.Sleep(300 * time.Millisecond)
			return Checks{}, nil
		}})
	mu.Lock()
	defer mu.Unlock()
	if res.Frames < 4*checks {
		t.Fatalf("%d frames for %d checks: the checks set the pace", res.Frames, checks)
	}
}
