package resolver

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type fixed struct {
	name    string
	outcome Outcome
	err     error
	calls   *int32
}

func (f fixed) Name() string { return f.name }
func (f fixed) Resolve(context.Context, Blocker) (Outcome, string, error) {
	if f.calls != nil {
		atomic.AddInt32(f.calls, 1)
	}
	return f.outcome, f.name + " detail", f.err
}

func TestChainStopsAtTheFirstResolvedOrFailed(t *testing.T) {
	var after int32
	c := Chain{Resolvers: []Resolver{fixed{name: "captcha", outcome: NotMine}, fixed{name: "login", outcome: Resolved}, fixed{name: "never", outcome: Resolved, calls: &after}}}
	steps, err := c.Resolve(context.Background(), Blocker{Kind: "login"})
	if err != nil || len(steps) != 2 || steps[1].Outcome != "resolved" || after != 0 {
		t.Fatalf("steps %+v err %v after %d", steps, err, after)
	}
	steps, err = Chain{Resolvers: []Resolver{fixed{name: "broken", err: errors.New("boom")}}}.Resolve(context.Background(), Blocker{Kind: "x"})
	if !errors.Is(err, ErrUnresolved) || steps[0].Outcome != "failed" {
		t.Fatalf("error resolver: %+v %v", steps, err)
	}
	// Without a configured last resolver an unhandled blocker stops.
	steps, err = Chain{Resolvers: []Resolver{fixed{name: "captcha", outcome: NotMine}}}.Resolve(context.Background(), Blocker{Kind: "popup"})
	if !errors.Is(err, ErrUnresolved) || steps[len(steps)-1].Resolver != "stop" {
		t.Fatalf("default last: %+v %v", steps, err)
	}
}

func solid(c color.Gray) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	draw.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{}, draw.Src)
	return img
}

func TestPauseNotifiesAndResumesWhenTheScreenChanges(t *testing.T) {
	var polls int32
	var notices []Notice
	p := Pause{Poll: time.Millisecond, Timeout: time.Second,
		Notify: NotifierFunc(func(_ context.Context, n Notice) error { notices = append(notices, n); return nil }),
		Observe: func(context.Context) (Observation, error) {
			if atomic.AddInt32(&polls, 1) < 3 {
				return Observation{Screen: "captcha", Frame: solid(color.Gray{40})}, nil
			}
			return Observation{Screen: "main", Frame: solid(color.Gray{200})}, nil
		}}
	out, detail, err := p.Resolve(context.Background(), Blocker{Kind: "captcha", Node: "Login", Screen: "captcha", Frame: solid(color.Gray{40})})
	if err != nil || out != Resolved || polls != 3 || len(notices) != 2 || !notices[1].Resumed {
		t.Fatalf("out %v %q err %v polls %d notices %+v", out, detail, err, polls, notices)
	}
}

func TestPauseUsesPixelsWithoutACatalogAndTimesOut(t *testing.T) {
	same := Pause{Poll: time.Millisecond, Timeout: 20 * time.Millisecond, Threshold: 0.05,
		Observe: func(context.Context) (Observation, error) { return Observation{Frame: solid(color.Gray{41})}, nil }}
	out, _, err := same.Resolve(context.Background(), Blocker{Kind: "unknown_screen", Frame: solid(color.Gray{40})})
	if err != nil || out != Failed {
		t.Fatalf("noise counted as a change: %v %v", out, err)
	}
	changed := same
	changed.Observe = func(context.Context) (Observation, error) { return Observation{Frame: solid(color.Gray{220})}, nil }
	if out, _, err := changed.Resolve(context.Background(), Blocker{Kind: "unknown_screen", Frame: solid(color.Gray{40})}); err != nil || out != Resolved {
		t.Fatalf("pixel change not seen: %v %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := same.Resolve(ctx, Blocker{Frame: solid(color.Gray{40})}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

// A stall climbs the ladder: the resolvers that cleared it before are
// passed over, the last one never is.
func TestChainSkipsTheRungsAlreadyUsed(t *testing.T) {
	var model int32
	c := Chain{Resolvers: []Resolver{fixed{name: "model", outcome: Resolved, calls: &model}, fixed{name: "computer", outcome: NotMine}},
		Last: fixed{name: "pause", outcome: Resolved}}
	steps, err := c.Resolve(context.Background(), Blocker{Kind: KindStalled, Skip: []string{"model", "pause"}})
	if err != nil || model != 0 || len(steps) != 3 || steps[0].Outcome != "not_mine" || steps[2].Resolver != "pause" || steps[2].Outcome != "resolved" {
		t.Fatalf("steps %+v err %v model %d", steps, err, model)
	}
	if !slices.Contains(DefaultKinds, KindStalled) {
		t.Fatal("the model-backed resolvers do not take a stall")
	}
}
