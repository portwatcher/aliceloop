package bridge

import (
	"context"
	"image"
)

// MaxTimedInputMS limits a delegated operation's time without local visual
// interrupt checks. Longer operations retain the runner's local subdivision.
const MaxTimedInputMS = 1000

// TimedMouseMover optionally executes an entire bounded relative movement at
// the controller. The caller has already applied duration jitter; the driver
// owns curve generation and waits, and must honor cancellation before returning.
// Relative deltas are not reference-resolution coordinates. The operation does
// not imply intermediate screenshots or local visual interrupt checks. The
// duration must not exceed MaxTimedInputMS.
type TimedMouseMover interface {
	TimedMouseMove(ctx context.Context, dx, dy, durationMS int) error
}

// TimedWheelInput optionally executes a bounded notch sequence at the
// controller. Interval jitter has already been applied once; the controller
// owns position jitter and waits between notches. at is in captured client
// pixels, or nil to leave the cursor where it is. Cancellation must finish or
// stop the sequence before returning. No intermediate visual polling is implied;
// the total intervals must not exceed MaxTimedInputMS.
type TimedWheelInput interface {
	TimedWheel(ctx context.Context, at *image.Point, notches, intervalMS int) error
}
