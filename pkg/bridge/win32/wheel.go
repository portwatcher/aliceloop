package win32

import (
	"context"
	"fmt"
	"image"
)

const (
	// wheelDelta is one notch in Windows wheel units (WHEEL_DELTA).
	wheelDelta = 120
	// mouseEventWheel is MOUSEEVENTF_WHEEL for SendInput.
	mouseEventWheel = 0x0800
	maxWheelNotches = 100
)

// Windows counts forward rotation, away from the user, as positive. Recipes
// count scrolling down as positive, like screen coordinates and web pages, so
// the sign flips at this boundary in both directions.

// wheelData is the SendInput mouseData for one notch in recipe direction.
func wheelData(notch int) uint32 { return uint32(int32(-notch * wheelDelta)) }

// wheelNotches turns Raw Input wheel deltas into recipe notches.
// High-resolution wheels report fractions of a notch; the remainder carries
// into the next report instead of being truncated away.
type wheelNotches struct{ rest int }

func (w *wheelNotches) add(delta int16) int {
	w.rest -= int(delta)
	n := w.rest / wheelDelta
	w.rest -= n * wheelDelta
	return n
}

// mouseWheel injects wheel notches into the focused target. The OS boundary
// is replaceable so tests never move the cursor or scroll another window.
type mouseWheel struct {
	focus func() error
	// move places the cursor at a client pixel, because applications scroll
	// the list under the cursor.
	move func(x, y int) error
	send func(data uint32) error
}

func (w mouseWheel) turn(ctx context.Context, at *image.Point, notches int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if notches == 0 || notches < -maxWheelNotches || notches > maxWheelNotches {
		return fmt.Errorf("invalid wheel notches: %d", notches)
	}
	if err := w.focus(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if at != nil {
		if err := w.move(at.X, at.Y); err != nil {
			return err
		}
	}
	notch := 1
	if notches < 0 {
		notch, notches = -1, -notches
	}
	// One event per notch: games often apply a single step per wheel message
	// regardless of its delta.
	for i := 0; i < notches; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := w.send(wheelData(notch)); err != nil {
			return err
		}
	}
	return nil
}
