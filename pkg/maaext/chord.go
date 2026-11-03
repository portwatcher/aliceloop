package maaext

import (
	"context"
	"errors"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Hold modifiers first, then use the driver's finite hold for the final key.
// Win32's hold detects focus loss. Reverse releases never reacquire focus and
// use a fresh context even if a press failed or the caller cancelled.
func holdDriverChord(ctx context.Context, d bridge.TargetDriver, toggle bridge.KeyToggle, keys []string, ms int) (err error) {
	var held []string
	defer func() {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		for i := len(held) - 1; i >= 0; i-- {
			err = errors.Join(err, toggle.KeyUp(release, held[i]))
		}
	}()
	for _, key := range keys[:len(keys)-1] {
		if err = ctx.Err(); err != nil {
			return err
		}
		// A failed press may have reached the device; attempt its release too.
		held = append(held, key)
		if err = toggle.KeyDown(ctx, key); err != nil {
			return err
		}
	}
	last := keys[len(keys)-1]
	err = d.KeyHold(ctx, last, ms)
	if err != nil {
		held = append(held, last)
	}
	return err
}

// Maa-owned controllers expose integer posts rather than driver methods.
func holdPostedChord(ctx context.Context, p inputPoster, keys []int, ms int) (err error) {
	var held []int
	defer func() {
		for i := len(held) - 1; i >= 0; i-- {
			err = errors.Join(err, p.keyUp(held[i]))
		}
	}()
	for _, key := range keys {
		if err = ctx.Err(); err != nil {
			return err
		}
		held = append(held, key)
		if err = p.keyDown(key); err != nil {
			return err
		}
	}
	return bridge.Wait(ctx, time.Duration(ms)*time.Millisecond)
}
