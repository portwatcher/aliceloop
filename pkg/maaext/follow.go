package maaext

import (
	"context"
	"errors"
	"fmt"
	"image"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// LiveInput is a follow leg's direct line to the session's driver: raw
// captures beside the input, relative moves every 10 ms and keys held by
// name, without Maa's controller queue between them, which would hold a
// mouse move back for a whole capture and turn the camera in steps.
type LiveInput interface {
	Capture(ctx context.Context) (image.Image, error)
	Move(ctx context.Context, dx, dy int) error
	Key(ctx context.Context, key string, down bool) error
	Foreground() bool
	// Serial says capture and input share one connection and must take
	// turns (an elevated helper's pipe).
	Serial() bool
}

// Live is the controller's driver as a LiveInput.
func (c *DriverController) Live() LiveInput { return driverLive{c} }

type driverLive struct{ c *DriverController }

func (l driverLive) Capture(ctx context.Context) (image.Image, error) {
	if rc, ok := l.c.Driver.(bridge.RawCapturer); ok {
		return rc.CaptureRaw(ctx)
	}
	img, _, err := l.c.Driver.Screencap(ctx)
	return img, err
}

func (l driverLive) Move(ctx context.Context, dx, dy int) error {
	l.c.markSent()
	// through an elevated helper a move that waited for the pipe stopped
	// the camera behind every capture: a driver that glides sends it on
	// without waiting (win32.Driver.MoveSmooth)
	if s, ok := l.c.Driver.(interface {
		MoveSmooth(context.Context, int, int) error
	}); ok {
		return s.MoveSmooth(ctx, dx, dy)
	}
	return l.c.Driver.MouseMoveRel(ctx, dx, dy)
}

func (l driverLive) Key(ctx context.Context, key string, down bool) error {
	t, ok := l.c.Driver.(bridge.KeyToggle)
	if !ok {
		return fmt.Errorf("%s cannot hold keys", l.c.Driver.Name())
	}
	l.c.markSent()
	if down {
		return t.KeyDown(ctx, key)
	}
	return t.KeyUp(ctx, key)
}

func (l driverLive) Foreground() bool {
	if f, ok := l.c.Driver.(interface{ Foreground() bool }); ok {
		return f.Foreground()
	}
	return true
}

func (l driverLive) Serial() bool {
	// a driver that captures in this process beside its elevated helper
	// sends only input through the helper's pipe, which takes one call at
	// a time by itself: input need not wait for a capture
	if c, ok := l.c.Driver.(interface{ CapturesLocally() bool }); ok && c.CapturesLocally() {
		return false
	}
	// nor does one whose moves glide: a move does not wait for a capture
	// (the pipe's own gate keeps the keys and captures in turn)
	if s, ok := l.c.Driver.(interface{ SmoothMoves() bool }); ok && s.SmoothMoves() {
		return false
	}
	e, ok := l.c.Driver.(interface{ Elevated() bool })
	return !ok || e.Elevated()
}

// markSent records an input, so Maa's next capture is not older than it.
func (c *DriverController) markSent() {
	c.mu.Lock()
	c.sent = true
	c.mu.Unlock()
}

// maaLive sends a follow leg's input through Maa's controller, for a
// controller AliceLoop does not drive itself (ADB): it works, but each
// capture holds the input back.
type maaLive struct{ l *maaLeg }

func (m maaLive) Capture(context.Context) (image.Image, error) { return freshFrame(m.l.ctx) }

func (m maaLive) Move(_ context.Context, dx, dy int) error {
	ctrl := m.l.ctx.GetTasker().GetController()
	if ctrl == nil {
		return errors.New("no controller bound")
	}
	return wait(ctrl.PostRelativeMove(int32(dx), int32(dy)))
}

func (m maaLive) Key(_ context.Context, key string, down bool) error {
	ctrl := m.l.ctx.GetTasker().GetController()
	if ctrl == nil {
		return errors.New("no controller bound")
	}
	if down {
		return m.l.key(ctrl, key, ctrl.PostKeyDown)
	}
	return m.l.key(ctrl, key, ctrl.PostKeyUp)
}

func (maaLive) Foreground() bool { return true }
func (maaLive) Serial() bool     { return true }

// followIO joins the input with the map's locator.
type followIO struct {
	LiveInput
	loc node.Map3DLocator
}

func (f followIO) Locate(ctx context.Context, img image.Image) (map3d.Fix, error) {
	return f.loc.Locate(ctx, img)
}

// LocateAt passes the follower's expected route time on when the locator
// takes one (the service's client does).
func (f followIO) LocateAt(ctx context.Context, img image.Image, t float64) (map3d.Fix, error) {
	if el, ok := f.loc.(follow.ExpectLocator); ok {
		return el.LocateAt(ctx, img, t)
	}
	return f.loc.Locate(ctx, img)
}

// FollowStep is one localized frame of a follow leg, kept as evidence.
type FollowStep struct {
	Fix     int     `json:"fix"`
	State   string  `json:"state"`
	Inliers int     `json:"inliers"`
	L       float64 `json:"l"`
	RouteT  float64 `json:"route_t"`
	Offset  float64 `json:"offset"`
	Mode    string  `json:"mode,omitempty"`
	YawErr  float64 `json:"yaw_err"`
	PitchE  float64 `json:"pitch_err"`
	Sprint  bool    `json:"sprint,omitempty"`
	Moving  bool    `json:"moving,omitempty"`
	// Sigma is the width of the belief about the progress (map units), Pace
	// the actor's speed over the author's, Blind whether the stretch is one
	// declared blind and Gated how many fixes were set aside so far.
	Sigma float64 `json:"sigma,omitempty"`
	Pace  float64 `json:"pace,omitempty"`
	// Arm is how far ahead of the fix's camera the actor was taken to be
	// (map units); L and Offset are the actor's, not the camera's.
	Arm     float64 `json:"arm,omitempty"`
	Blind   bool    `json:"blind,omitempty"`
	Gated   int     `json:"gated,omitempty"`
	Reflex  string  `json:"reflex,omitempty"`
	Elapsed float64 `json:"elapsed_s"`
}

type followDetail struct {
	Result follow.Result `json:"result"`
}

// ranError is a follow leg's failure after its loop ran and recorded it.
type ranError struct{ error }

func (e ranError) Unwrap() error { return e.error }

// errMaxSteps ends a follow leg that localized max_steps frames.
var errMaxSteps = errors.New("max_steps frames localized")

// followLeg is AliceNavigate with follow steering (node.FollowSpec): the
// leg runs pkg/follow's loop on the session's driver while the pipeline
// waits, checking the reflexes on every frame it localizes.
func (c *Components) followLeg(task string, p node.NavigateParams, io *maaLeg) error {
	ctx, cancel := context.WithTimeout(c.context(), time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	loc, err := io.Map3D(ctx, *p.Localizer.Map3D)
	if err != nil {
		return err
	}
	route, err := io.MapRoute(p.Localizer.Map3D.Map)
	if err != nil {
		return err
	}
	f, err := p.NewFollower(route)
	if err != nil {
		return err
	}
	var live LiveInput = maaLive{io}
	if c.Live != nil {
		live = c.Live
	}
	// The driver brings the game to the front before an input; the leg's
	// loop only sends input while it is there, so start it with one.
	if !live.Foreground() {
		if err := live.Move(ctx, 0, 0); err != nil {
			return err
		}
	}
	forward, sprint, takeOff := p.FollowKeys()
	start := time.Now()
	var mu sync.Mutex // the last status, between the two loops
	var last follow.Decision
	fixes := 0
	opts := follow.RunOptions{
		Forward: forward, Sprint: sprint, TakeOff: takeOff, Serial: live.Serial(), ProgressTimeout: p.ProgressTimeout(),
		OnTick: func(_ time.Time, d follow.Decision) {
			mu.Lock()
			last = d
			mu.Unlock()
		},
		OnFix: func(img image.Image, fix map3d.Fix, _ time.Time) {
			io.lastFrame = img
			mu.Lock()
			d := last
			mu.Unlock()
			fixes++
			st := d.Status
			c.record(node.Navigate+".step", task, true, FollowStep{Fix: fixes, State: fix.State, Inliers: fix.Inliers, L: st.L,
				RouteT: fix.RouteT, Offset: st.Offset, Mode: string(st.Mode), YawErr: follow.Wrap(st.YawDes - st.YawEst),
				PitchE: st.PitchDes - st.PitchEst, Sprint: d.Sprint, Moving: d.Forward, Sigma: st.Sigma, Pace: st.Pace, Arm: st.Arm, Blind: st.Blind,
				Gated: st.Gated, Elapsed: time.Since(start).Seconds()}, nil, nil)
			if fixes >= p.MaxSteps {
				stop(errMaxSteps)
			}
		},
	}
	opts.FixInterval = p.FixInterval()
	if signals := p.FollowSignals(); len(signals) > 0 {
		opts.Signals = func(_ context.Context, img image.Image) ([]string, error) {
			return io.matchAll(img, signals)
		}
	}
	if len(p.Reflexes) > 0 {
		opts.Interrupt = func(_ context.Context, img image.Image) (string, error) {
			return io.matchReflex(img, p.Reflexes)
		}
		opts.Handle = func(_ context.Context, name string) error {
			c.record(node.Navigate+".step", task, true, FollowStep{Fix: fixes, Reflex: name, Elapsed: time.Since(start).Seconds()}, nil, nil)
			return io.runTask(name)
		}
	}
	res, err := follow.Run(ctx, f, followIO{LiveInput: live, loc: loc}, opts)
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, errMaxSteps) {
		err = fmt.Errorf("%s: %w", node.Navigate, cause)
	}
	c.record(node.Navigate, task, err == nil, followDetail{Result: res}, err, io.lastFrame)
	if err != nil {
		return ranError{err}
	}
	return nil
}

// matchAll names the nodes whose recognition hits on img.
func (l *maaLeg) matchAll(img image.Image, nodes []string) ([]string, error) {
	var hit []string
	for _, name := range nodes {
		d, err := l.ctx.RunRecognition(name, img)
		if err != nil {
			return nil, fmt.Errorf("follow signal %s: %w", name, err)
		}
		if d != nil && d.Hit {
			hit = append(hit, name)
		}
	}
	return hit, nil
}

// matchReflex names the first reflex node whose recognition hits on img.
func (l *maaLeg) matchReflex(img image.Image, nodes []string) (string, error) {
	for _, name := range nodes {
		d, err := l.ctx.RunRecognition(name, img)
		if err != nil {
			return "", fmt.Errorf("reflex %s: %w", name, err)
		}
		if d != nil && d.Hit {
			return name, nil
		}
	}
	return "", nil
}
