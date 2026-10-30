package maaext

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/portwatcher/aliceloop/pkg/cond"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

type requireDetail struct {
	Values map[string]string  `json:"values,omitempty"`
	Input  *node.Input        `json:"input,omitempty"`
	Macro  *node.MacroOutcome `json:"macro,omitempty"`
	rescanDetail
}

// rescanDetail says how many further frames an action needed and why the
// first one did not do.
type rescanDetail struct {
	Rescans int    `json:"rescans,omitempty"`
	Retried string `json:"retried,omitempty"`
}

// RescanDelay separates the further frames of an action (node.DefaultRescans).
const RescanDelay = 500 * time.Millisecond

// rescan runs attempt on a fresh frame until it succeeds, up to further
// more times after the first, RescanDelay apart. Each attempt judges one
// frame whole; the detail records how many frames it took and the first
// failure. The last error is returned.
func rescan(ctx context.Context, further int, attempt func() error) (rescanDetail, error) {
	var d rescanDetail
	for {
		err := attempt()
		if err == nil || d.Rescans >= further {
			return d, err
		}
		if d.Retried == "" {
			d.Retried = err.Error()
		}
		select {
		case <-ctx.Done():
			return d, err
		case <-time.After(RescanDelay):
		}
		d.Rescans++
	}
}

// require is AliceRequire: capture, observe, authorize and act on one frame,
// rescanning (RequireParams.Rescans) while the frame does not authorize.
// The authorization frame is always saved as evidence.
func (c *Components) require(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p node.RequireParams
	if err := decode(arg.CustomActionParam, &p); err != nil {
		c.record(node.Require, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	if err := p.Validate(); err != nil {
		c.record(node.Require, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	var img image.Image
	var o node.Observed
	var in node.Input
	rs, err := rescan(c.context(), p.RescanCount(), func() error {
		var err error
		if img, err = freshFrame(ctx); err != nil {
			return err
		}
		if o, err = node.ObserveAll(p.Readings, frameObserver{ctx, img}); err != nil {
			return err
		}
		in, err = p.Authorize(o)
		return err
	})
	detail := requireDetail{Values: o.Values, rescanDetail: rs}
	if err == nil {
		detail.Input = &in
		if in.MacroObserved() {
			var outcome node.MacroOutcome
			outcome, err = c.observedMacro(ctx, in)
			detail.Macro = &outcome
		} else {
			err = c.act(ctx, in)
		}
	}
	c.record(node.Require, arg.CurrentTaskName, err == nil, detail, err, img)
	return err == nil
}

// act sends the authorized input through Maa, so it appears in the task's
// action details. A click targets the exact center pixel. A held key, a
// mouse movement and a macro go to the session's Hold, Move and Macro when
// it has them (a custom controller whose driver owns the timing); otherwise
// through Maa's LongPressKey, the controller's relative move, and key
// actions with local waits.
func (c *Components) act(ctx *maa.Context, in node.Input) error {
	var detail *maa.ActionDetail
	var err error
	switch {
	case in.Key != nil && in.HoldMS != nil && c.Hold != nil:
		return c.Hold(*in.Key, *in.HoldMS)
	case in.Move != nil && c.Move != nil:
		return c.Move(in.Move.DX, in.Move.DY)
	case in.Move != nil:
		return relativeMove(ctx, in.Move.DX, in.Move.DY)
	case len(in.Macro) > 0 && c.Macro != nil:
		return c.Macro(c.context(), in.Macro)
	case len(in.Macro) > 0:
		return c.macroThroughMaa(ctx, in.Macro)
	case in.Key != nil && in.HoldMS != nil:
		hold := time.Duration(*in.HoldMS) * time.Millisecond
		detail, err = ctx.RunActionDirect(maa.ActionTypeLongPressKey, &maa.LongPressKeyParam{Key: []int{*in.Key}, Duration: &hold}, maa.Rect{}, nil)
	case in.Click != nil:
		x, y := in.Click.Center()
		point := maa.Rect{x, y, 1, 1}
		detail, err = ctx.RunActionDirect(maa.ActionTypeClick, &maa.ClickParam{Target: maa.NewTargetRect(point)}, point, nil)
	case in.Key != nil:
		detail, err = ctx.RunActionDirect(maa.ActionTypeClickKey, &maa.ClickKeyParam{Key: []int{*in.Key}}, maa.Rect{}, nil)
	default:
		return fmt.Errorf("no input")
	}
	if err != nil {
		return err
	}
	if detail == nil || !detail.Success {
		return fmt.Errorf("input action failed")
	}
	return nil
}

type numericDetail struct {
	Values   map[string]string     `json:"values,omitempty"`
	Snapshot *cond.NumericSnapshot `json:"snapshot,omitempty"`
	Deltas   []cond.DeltaEvidence  `json:"deltas,omitempty"`
	rescanDetail
}

// snapshot is AliceSnapshot, rescanning while a reading is missing.
func (c *Components) snapshot(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p node.SnapshotParams
	if err := decode(arg.CustomActionParam, &p); err != nil {
		c.record(node.Snapshot, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	var img image.Image
	var detail numericDetail
	rs, err := rescan(c.context(), p.RescanCount(), func() error {
		var err error
		if img, err = freshFrame(ctx); err != nil {
			return err
		}
		o, err := node.ObserveAll(p.Readings, frameObserver{ctx, img})
		detail.Values = o.Values
		if err != nil {
			return err
		}
		snap, err := c.Store.Capture(p, o)
		if err == nil {
			detail.Snapshot = &snap
		}
		return err
	})
	detail.rescanDetail = rs
	c.record(node.Snapshot, arg.CurrentTaskName, err == nil, detail, err, img)
	return err == nil
}

// verifyDelta is AliceVerifyDelta, rescanning while a reading is missing or
// a change does not verify (a counter still animating). A snapshot is
// consumed only by a frame that verifies, so every rescan judges the same
// baseline.
func (c *Components) verifyDelta(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p node.VerifyDeltaParams
	if err := decode(arg.CustomActionParam, &p); err != nil {
		c.record(node.VerifyDelta, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	var img image.Image
	var detail numericDetail
	rs, err := rescan(c.context(), p.RescanCount(), func() error {
		var err error
		if img, err = freshFrame(ctx); err != nil {
			return err
		}
		o, err := node.ObserveAll(p.Readings, frameObserver{ctx, img})
		detail.Values = o.Values
		if err != nil {
			return err
		}
		detail.Deltas, err = c.Store.Verify(p, o)
		return err
	})
	detail.rescanDetail = rs
	c.record(node.VerifyDelta, arg.CurrentTaskName, err == nil, detail, err, img)
	return err == nil
}

type resolveDetail struct {
	Blocker resolver.Blocker `json:"blocker"`
	Steps   []resolver.Step  `json:"steps"`
}

// resolve is AliceResolve. Without a configured last resolver the default
// pause observes through this task's controller.
func (c *Components) resolve(ctx *maa.Context, arg *maa.CustomActionArg) bool {
	var p node.ResolveParams
	err := decode(arg.CustomActionParam, &p)
	if err == nil {
		err = p.Validate()
	}
	if err != nil {
		c.record(node.Resolve, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	img, err := freshFrame(ctx)
	if err != nil {
		c.record(node.Resolve, arg.CurrentTaskName, false, nil, err, nil)
		return false
	}
	actor := sessionActor{ctx: ctx, c: c}
	b := resolver.Blocker{Kind: p.Kind, Node: arg.CurrentTaskName, Reason: p.Reason, At: c.now(), Frame: img, Recoveries: c.Recoveries, Actor: actor}
	if len(c.Catalog.Screens) > 0 {
		if got, err := c.classify(ctx, img); err == nil {
			b.Screen = got.Screen
		}
	}
	// A blocker a recovery sub-task raises is nested: the chain runs for
	// it too, but a model-backed resolver declines it.
	b.Nested = !c.resolving.CompareAndSwap(false, true)
	if !b.Nested {
		defer c.resolving.Store(false)
	}
	chain := c.Resolvers
	if chain.Last == nil {
		chain.Last = resolver.Pause{Notify: c.notifier(), Observe: actor.Observe}
	}
	c.record(node.Resolve, arg.CurrentTaskName, false, resolveDetail{Blocker: b}, nil, img)
	steps, err := chain.Resolve(c.context(), b)
	if err != nil {
		err = fmt.Errorf("%s at %s on screen %q (%s): %w", b.Kind, b.Node, b.Screen, b.Reason, err)
	}
	c.record(node.Resolve, arg.CurrentTaskName, err == nil, resolveDetail{Blocker: b, Steps: steps}, err, nil)
	return err == nil
}

// sessionActor is the resolver.Actor of one AliceResolve callback: it runs
// a recovery node as a sub-task of the blocked task and observes through
// the task's controller.
type sessionActor struct {
	ctx *maa.Context
	c   *Components
}

func (a sessionActor) Act(_ context.Context, name string) error {
	detail, err := a.ctx.RunTask(name)
	if err != nil {
		return err
	}
	if detail == nil || !detail.Status.Success() {
		return fmt.Errorf("recovery %s did not succeed", name)
	}
	return nil
}

func (a sessionActor) Observe(context.Context) (resolver.Observation, error) {
	frame, err := freshFrame(a.ctx)
	if err != nil {
		return resolver.Observation{}, err
	}
	obs := resolver.Observation{Frame: frame}
	if len(a.c.Catalog.Screens) > 0 {
		if got, err := a.c.classify(a.ctx, frame); err == nil {
			obs.Screen = got.Screen
		}
	}
	return obs, nil
}

// notifier sends pause notices to the configured sinks and the evidence.
func (c *Components) notifier() resolver.Notifier {
	sinks := resolver.Notifiers{resolver.NotifierFunc(func(_ context.Context, n resolver.Notice) error {
		c.record("resolver.notice", n.Blocker.Node, n.Resumed, n, nil, nil)
		return nil
	})}
	if c.Notify != nil {
		sinks = append(sinks, c.Notify)
	}
	return sinks
}
