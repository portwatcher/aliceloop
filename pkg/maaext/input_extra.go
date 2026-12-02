package maaext

import (
	"context"
	"errors"
	"fmt"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// taskController is the controller bound to the context's tasker.
func taskController(ctx *maa.Context) (*maa.Controller, error) {
	t := ctx.GetTasker()
	if t == nil {
		return nil, errors.New("no tasker in context")
	}
	ctrl := t.GetController()
	if ctrl == nil {
		return nil, errors.New("no controller bound")
	}
	return ctrl, nil
}

// inputPoster is the input an observed macro sends when the session has no
// driver hooks. Each post is waited for, so the steps keep their order and
// timing.
type inputPoster interface {
	keyDown(code int) error
	keyUp(code int) error
	moveRel(dx, dy int) error
}

// controllerInput posts through the task's Maa controller (its Win32 or
// ADB controller). Controller posts are thread-safe, so the macro's input
// goroutine uses it while the callback thread captures; the Context itself
// stays on the callback thread.
type controllerInput struct{ ctrl *maa.Controller }

func (c controllerInput) keyDown(code int) error { return wait(c.ctrl.PostKeyDown(int32(code))) }
func (c controllerInput) keyUp(code int) error   { return wait(c.ctrl.PostKeyUp(int32(code))) }
func (c controllerInput) moveRel(dx, dy int) error {
	return wait(c.ctrl.PostRelativeMove(int32(dx), int32(dy)))
}

// relativeMove posts one relative cursor move through Maa's controller, for
// a session whose Components have no Move of their own.
func relativeMove(ctx *maa.Context, dx, dy int) error {
	ctrl, err := taskController(ctx)
	if err != nil {
		return err
	}
	return controllerInput{ctrl}.moveRel(dx, dy)
}

// runMacroSteps sends timed steps through p: a tap is a down event,
// node.MacroTapMS and an up event, a hold the same around hold_ms, and a
// wait releases nothing. Captures go on between the events.
func runMacroSteps(ctx context.Context, p inputPoster, steps []node.MacroStep) error {
	for _, s := range steps {
		var err error
		if len(s.Chord) > 0 {
			err = holdPostedChord(ctx, p, s.Chord, max(s.HoldMS, node.MacroTapMS))
		} else if s.Key == nil {
			err = bridge.Wait(ctx, time.Duration(s.WaitMS)*time.Millisecond)
		} else {
			err = holdThrough(ctx, p, *s.Key, max(s.HoldMS, node.MacroTapMS))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// holdThrough holds the key for ms; the release follows even a cancelled
// hold.
func holdThrough(ctx context.Context, p inputPoster, code, ms int) error {
	if err := p.keyDown(code); err != nil {
		return err
	}
	held := bridge.Wait(ctx, time.Duration(ms)*time.Millisecond)
	return errors.Join(held, p.keyUp(code))
}

// macroThroughMaa runs a macro as Maa key actions with local waits, for a
// session without an observed macro's watch: the actions appear in the
// task's action details.
func (c *Components) macroThroughMaa(ctx *maa.Context, steps []node.MacroStep) error {
	for _, s := range steps {
		if len(s.Chord) > 0 {
			ctrl, err := taskController(ctx)
			if err != nil {
				return err
			}
			if err := runMacroSteps(c.context(), controllerInput{ctrl}, []node.MacroStep{s}); err != nil {
				return err
			}
			continue
		}
		if s.Key == nil {
			if err := bridge.Wait(c.context(), time.Duration(s.WaitMS)*time.Millisecond); err != nil {
				return err
			}
			continue
		}
		var detail *maa.ActionDetail
		var err error
		if s.HoldMS > 0 {
			hold := time.Duration(s.HoldMS) * time.Millisecond
			detail, err = ctx.RunActionDirect(maa.ActionTypeLongPressKey, &maa.LongPressKeyParam{Key: []int{*s.Key}, Duration: &hold}, maa.Rect{}, nil)
		} else {
			detail, err = ctx.RunActionDirect(maa.ActionTypeClickKey, &maa.ClickKeyParam{Key: []int{*s.Key}}, maa.Rect{}, nil)
		}
		if err != nil {
			return err
		}
		if detail == nil || !detail.Success {
			return fmt.Errorf("macro key %d failed", *s.Key)
		}
	}
	return nil
}
