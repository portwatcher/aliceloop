package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/seek"
)

// markerStep is a hud_marker leg's state about twice a second, kept as
// evidence.
type markerStep struct {
	Elapsed float64     `json:"elapsed_s"`
	Marks   int         `json:"marks"`
	Status  seek.Status `json:"status"`
}

type markerDetail struct {
	Result seek.Result `json:"result"`
}

// markerLeg is AliceNavigate with the hud_marker target (node.MarkerSpec):
// pkg/seek's loop on the session's driver while the pipeline waits,
// reading the marker node's boxes and the arrive nodes on every frame, a
// frame of the recipe's client size (liveFor). A leg whose marker stopped
// coming nearer fails with seek.ErrStalled, so the recipe's on_error can
// recover.
func (c *Components) markerLeg(task string, p node.NavigateParams, io *maaLeg) error {
	ctx, cancel := context.WithTimeout(c.context(), time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	s, err := seek.New(p.SeekParams())
	if err != nil {
		return err
	}
	live, err := c.liveFor(io)
	if err != nil {
		return err
	}
	if !live.Foreground() {
		if err := live.Move(ctx, 0, 0); err != nil {
			return err
		}
	}
	m := p.Target.Marker
	start := time.Now()
	var mu sync.Mutex // the last status, between the two loops
	var last seek.Status
	var lastStep, lastFrame time.Time
	opts := seek.RunOptions{
		Forward: p.Controls.Effective().Forward, TakeOff: m.TakeOff, Serial: live.Serial(),
		Look: func(_ context.Context, img image.Image) ([]image.Rectangle, bool, error) {
			for _, n := range m.Arrive {
				hit, err := io.hits(img, n)
				if err != nil || hit {
					return nil, hit, err
				}
			}
			obs, err := frameObserver{io.ctx, img}.Observe(m.Node)
			if err != nil {
				return nil, false, fmt.Errorf("%s: %w", m.Node, err)
			}
			marks := make([]image.Rectangle, 0, len(obs.Boxes))
			for _, b := range obs.Boxes {
				marks = append(marks, image.Rect(b.X, b.Y, b.X+b.W, b.Y+b.H))
			}
			return marks, false, nil
		},
		OnTick: func(_ time.Time, d seek.Decision) {
			mu.Lock()
			last = d.Status
			mu.Unlock()
		},
		OnFrame: func(img image.Image, f seek.Frame, at time.Time) {
			io.lastFrame = img
			if at.Sub(lastStep) < 500*time.Millisecond {
				return
			}
			lastStep = at
			mu.Lock()
			step := markerStep{Elapsed: at.Sub(start).Seconds(), Marks: len(f.Marks), Status: last}
			mu.Unlock()
			// a frame a second: what the marker node took for the marker
			var frame image.Image
			if at.Sub(lastFrame) >= time.Second {
				frame, lastFrame = img, at
			}
			c.record(node.Navigate+".step", task, true, step, nil, frame)
		},
	}
	res, err := seek.Run(ctx, s, combatLive{live}, opts)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("%s: not arrived within %d ms", node.Navigate, p.TimeoutMS)
	}
	c.record(node.Navigate, task, err == nil, markerDetail{Result: res}, err, io.lastFrame)
	if err != nil {
		return ranError{err}
	}
	return nil
}
