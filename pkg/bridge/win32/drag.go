package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// dragSteps is how many cursor moves a drag makes between press and
// release; games pan a map by the cursor's motion while the button is down.
const dragSteps = 20

// maxDragMS bounds one drag's duration.
const maxDragMS = 60000

// mouseDrag presses the left button at one client pixel, moves the cursor
// to another in dragSteps moves spread over the duration, and releases it
// there: the foreground counterpart of the posted-message swipe, for a game
// that reads only real input (InputMethod 1). The OS boundary is
// replaceable so tests never move the cursor or press a button on the test
// machine.
type mouseDrag struct {
	focus func() error
	// move places the cursor at a client pixel.
	move   func(x, y int) error
	button func(down bool) error
	wait   func(context.Context, time.Duration) error
}

// drag releases the button even when it is cancelled or a move fails, so
// no button is left pressed system-wide.
func (m mouseDrag) drag(ctx context.Context, x1, y1, x2, y2, ms int) (err error) {
	if ms < 0 || ms > maxDragMS {
		return fmt.Errorf("invalid drag duration: %d ms", ms)
	}
	if err := focusedInput(ctx, m.focus, func() error { return m.move(x1, y1) }); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := m.button(true); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, m.button(false)) }()
	for i := 1; i <= dragSteps; i++ {
		if err := m.wait(ctx, time.Duration(ms)*time.Millisecond/dragSteps); err != nil {
			return err
		}
		if err := m.move(x1+(x2-x1)*i/dragSteps, y1+(y2-y1)*i/dragSteps); err != nil {
			return err
		}
	}
	return nil
}
