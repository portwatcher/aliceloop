package resolver

import (
	"context"
	"fmt"
	"image"
	"time"
)

// Notice is what the pause resolver tells the user.
type Notice struct {
	Blocker Blocker `json:"blocker"`
	Message string  `json:"message"`
	// Resumed is set on the second notice, when the screen changed.
	Resumed bool `json:"resumed,omitempty"`
}

// Notifier delivers a notice. Log and the console event stream are the
// built-in sinks; Push is the hook for a phone notification, left to the
// owner.
type Notifier interface {
	Notify(ctx context.Context, n Notice) error
}

// NotifierFunc adapts a function.
type NotifierFunc func(context.Context, Notice) error

func (f NotifierFunc) Notify(ctx context.Context, n Notice) error { return f(ctx, n) }

// Notifiers fans a notice out to every sink; one failing sink does not
// silence the others, and the first error is returned.
type Notifiers []Notifier

func (ns Notifiers) Notify(ctx context.Context, n Notice) error {
	var first error
	for _, s := range ns {
		if s == nil {
			continue
		}
		if err := s.Notify(ctx, n); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Observation is the current screen as the pause resolver compares it.
type Observation struct {
	// Screen is the catalog classification, when a catalog exists.
	Screen string
	Frame  image.Image
}

// Pause is the default last resolver. It notifies (log, console event, and
// the optional push hook), then polls the screen and reports Resolved once
// the screen changed: a different known catalog screen, or, when the
// classification cannot tell, a frame that differs from the blocker's frame
// by more than Threshold. It never presses anything.
type Pause struct {
	Observe func(context.Context) (Observation, error)
	Notify  Notifier
	// Poll is the observation interval (default 2s).
	Poll time.Duration
	// Timeout ends the pause as Failed (default 30 minutes; the run's own
	// wall cap still applies).
	Timeout time.Duration
	// Threshold is the mean absolute luminance change, 0–1, on a coarse
	// grid that counts as a changed screen (default 0.08).
	Threshold float64
}

func (Pause) Name() string { return "pause" }

func (p Pause) Resolve(ctx context.Context, b Blocker) (Outcome, string, error) {
	if p.Observe == nil {
		return Failed, "pause has no screen observer", nil
	}
	poll, timeout, threshold := p.Poll, p.Timeout, p.Threshold
	if poll <= 0 {
		poll = 2 * time.Second
	}
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	if threshold <= 0 {
		threshold = 0.08
	}
	msg := fmt.Sprintf("paused at %s: %s %s; resolve it in the game, the run resumes when the screen changes", b.Node, b.Kind, b.Reason)
	if p.Notify != nil {
		if err := p.Notify.Notify(ctx, Notice{Blocker: b, Message: msg}); err != nil {
			return Failed, "", fmt.Errorf("notify: %w", err)
		}
	}
	base := Grid(b.Frame)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return Failed, fmt.Sprintf("screen unchanged after %s", timeout), nil
			}
			return Failed, "", ctx.Err()
		case <-ticker.C:
		}
		obs, err := p.Observe(ctx)
		if err != nil {
			continue
		}
		changed := false
		switch {
		case b.Screen != "" && obs.Screen != "" && obs.Screen != "unknown" && obs.Screen != "ambiguous":
			changed = obs.Screen != b.Screen
		default:
			cur := Grid(obs.Frame)
			if cur == nil {
				continue
			}
			if base == nil {
				// Without the blocker's frame the first poll is the baseline.
				base = cur
				continue
			}
			changed = base.Distance(cur) > threshold
		}
		if !changed {
			continue
		}
		detail := fmt.Sprintf("screen changed to %q", obs.Screen)
		if p.Notify != nil {
			_ = p.Notify.Notify(ctx, Notice{Blocker: b, Message: "resumed: " + detail, Resumed: true})
		}
		return Resolved, detail, nil
	}
}

// LuminanceGrid is a coarse 32×18 average-luminance thumbnail, robust to
// capture noise and cheap enough to compute every poll.
type LuminanceGrid []float64

const gridW, gridH = 32, 18

// Grid samples img; a nil image yields nil.
func Grid(img image.Image) LuminanceGrid {
	if img == nil || img.Bounds().Empty() {
		return nil
	}
	b := img.Bounds()
	out := make(LuminanceGrid, gridW*gridH)
	counts := make([]int, gridW*gridH)
	step := max(1, min(b.Dx()/gridW, b.Dy()/gridH)/4)
	for y := b.Min.Y; y < b.Max.Y; y += step {
		gy := (y - b.Min.Y) * gridH / b.Dy()
		for x := b.Min.X; x < b.Max.X; x += step {
			gx := (x - b.Min.X) * gridW / b.Dx()
			r, g, bl, _ := img.At(x, y).RGBA()
			out[gy*gridW+gx] += (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)) / 65535
			counts[gy*gridW+gx]++
		}
	}
	for i := range out {
		if counts[i] > 0 {
			out[i] /= float64(counts[i])
		}
	}
	return out
}

// Distance is the mean absolute difference of two grids; grids of different
// sizes are maximally different.
func (g LuminanceGrid) Distance(o LuminanceGrid) float64 {
	if len(g) == 0 || len(g) != len(o) {
		return 1
	}
	sum := 0.0
	for i := range g {
		d := g[i] - o[i]
		if d < 0 {
			d = -d
		}
		sum += d
	}
	return sum / float64(len(g))
}

// LogNotifier prints notices, for the CLI and the console log.
type LogNotifier struct {
	Printf func(format string, args ...any)
}

func (l LogNotifier) Notify(_ context.Context, n Notice) error {
	if l.Printf != nil {
		l.Printf("resolver: %s", n.Message)
	}
	return nil
}
