package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type keyboardController struct {
	focus      func() error
	foreground func() bool
	scan       func(int) (keyboardInput, error)
	send       func(keyboardInput) error
}

func (k keyboardController) hold(ctx context.Context, name string, ms int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ms < 0 || ms > 360000 {
		return fmt.Errorf("invalid keyboard hold duration: %d", ms)
	}
	vk, err := KeyCode(name)
	if err != nil {
		return err
	}
	key, err := k.scan(vk)
	if err != nil {
		return err
	}
	if err = k.focus(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = k.send(key); err != nil {
		return err
	}
	wait := waitKeyboardHold(ctx, time.Duration(ms)*time.Millisecond, k.foreground)
	// Release the same scan code even after Stop or loss of focus. Refocusing or
	// skipping key-up here could leave a system-wide key pressed.
	key.Flags |= keyUp
	return errors.Join(wait, k.send(key))
}

func waitKeyboardHold(ctx context.Context, duration time.Duration, foreground func() bool) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !foreground() {
			return fmt.Errorf("target window lost focus; released the held key")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
		}
	}
}
