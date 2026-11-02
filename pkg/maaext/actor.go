package maaext

import (
	"context"
	"fmt"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// sessionActor is the resolver.Actor and resolver.Inputs of one
// AliceResolve callback: it runs a recovery node as a sub-task of the
// blocked task, observes through the task's controller, and sends the
// computer-use resolver's inputs through Maa's direct actions, so they
// appear in the task's action details like every other input.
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

// Click sends one click of button ("left", "right", "middle") at the
// exact pixel.
func (a sessionActor) Click(_ context.Context, x, y int, button string) error {
	contact := map[string]int{"left": 0, "right": 1, "middle": 2}[strings.ToLower(button)]
	point := maa.Rect{x, y, 1, 1}
	return a.direct(a.ctx.RunActionDirect(maa.ActionTypeClick, &maa.ClickParam{Target: maa.NewTargetRect(point), Contact: contact}, point, nil))
}

// Key taps one key by its driver name, as the platform codes it.
func (a sessionActor) Key(_ context.Context, name string) error {
	code, err := a.keyCode(name)
	if err != nil {
		return err
	}
	return a.direct(a.ctx.RunActionDirect(maa.ActionTypeClickKey, &maa.ClickKeyParam{Key: []int{code}}, maa.Rect{}, nil))
}

// Type enters text through the controller's text input.
func (a sessionActor) Type(_ context.Context, text string) error {
	return a.direct(a.ctx.RunActionDirect(maa.ActionTypeInputText, &maa.InputTextParam{InputText: text}, maa.Rect{}, nil))
}

// Drag holds the left button (or first touch contact) through Maa's Swipe.
func (a sessionActor) Drag(_ context.Context, x, y, x2, y2, ms int) error {
	start, end := maa.Rect{x, y, 1, 1}, maa.Rect{x2, y2, 1, 1}
	return a.direct(a.ctx.RunActionDirect(maa.ActionTypeSwipe, &maa.SwipeParam{
		Begin: maa.NewTargetRect(start), End: []maa.Target{maa.NewTargetRect(end)},
		Duration: []time.Duration{time.Duration(ms) * time.Millisecond},
	}, start, nil))
}

// Scroll sends wheel notches at a point: positive scrolls down in
// AliceLoop's convention, which Maa codes as a negative dy of 120 each.
func (a sessionActor) Scroll(_ context.Context, x, y, notches int) error {
	point := maa.Rect{x, y, 1, 1}
	return a.direct(a.ctx.RunActionDirect(maa.ActionTypeScroll, &maa.ScrollParam{Target: maa.NewTargetRect(point), Dy: -notches * 120}, point, nil))
}

func (a sessionActor) keyCode(name string) (int, error) {
	lookup := win32.KeyCode
	if a.c.Android {
		lookup = adb.KeyCode
	}
	code, err := lookup(name)
	if err != nil {
		return 0, fmt.Errorf("key %s: %w", name, err)
	}
	return code, nil
}

func (sessionActor) direct(detail *maa.ActionDetail, err error) error {
	if err != nil {
		return err
	}
	if detail == nil || !detail.Success {
		return fmt.Errorf("input action failed")
	}
	return nil
}
