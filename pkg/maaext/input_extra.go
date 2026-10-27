package maaext

import (
	"errors"
	"fmt"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// relativeMove posts one relative cursor move through Maa's controller, for
// a session whose Components have no Move of their own.
func relativeMove(ctx *maa.Context, dx, dy int) error {
	t := ctx.GetTasker()
	if t == nil {
		return errors.New("no tasker in context")
	}
	ctrl := t.GetController()
	if ctrl == nil {
		return errors.New("no controller bound")
	}
	job, err := ctrl.PostRelativeMove(int32(dx), int32(dy))
	if err != nil {
		return err
	}
	if !job.Wait().Success() {
		return fmt.Errorf("relative move failed: %v", job.Error())
	}
	return nil
}

// macroThroughMaa runs a macro as Maa key actions with local waits, for a
// controller without a timed macro of its own.
func (c *Components) macroThroughMaa(ctx *maa.Context, steps []node.MacroStep) error {
	for _, s := range steps {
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
