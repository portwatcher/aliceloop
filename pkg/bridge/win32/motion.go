package win32

import (
	"context"
	"time"
)

// A relative mouse move is sent as a hand moves a mouse: many small
// packets over a short time, not one. One packet of 700 units turned Aion
// 2's camera in a jump that overshot, and the same move landed on different
// angles from run to run (2026-11-03, the owner watching).
const (
	// motionStepUnits is the largest move per packet on either axis.
	motionStepUnits = 24
	// motionStepEvery is the time between packets.
	motionStepEvery = 8 * time.Millisecond
	// maxMotionSteps bounds one move's packets (about 0.65 s).
	maxMotionSteps = 80
)

// mouseMotion moves the mouse by dx, dy in motionSteps packets spread over
// time. The OS boundary is replaceable so tests never move the mouse.
type mouseMotion struct {
	focus func() error
	send  func(dx, dy int) error
	wait  func(context.Context, time.Duration) error
}

// motionSteps is the packet count for a move: enough that no packet moves
// more than motionStepUnits on an axis, at most maxMotionSteps.
func motionSteps(dx, dy int) int {
	n := (max(abs(dx), abs(dy)) + motionStepUnits - 1) / motionStepUnits
	return min(max(n, 1), maxMotionSteps)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// move sends the packets; their sum is exactly dx, dy. A cancellation or a
// lost focus stops it between packets.
func (m mouseMotion) move(ctx context.Context, dx, dy int) error {
	n := motionSteps(dx, dy)
	sentX, sentY := 0, 0
	for i := 1; i <= n; i++ {
		x, y := dx*i/n, dy*i/n
		if err := focusedInput(ctx, m.focus, func() error { return m.send(x-sentX, y-sentY) }); err != nil {
			return err
		}
		sentX, sentY = x, y
		if i < n {
			if err := m.wait(ctx, motionStepEvery); err != nil {
				return err
			}
		}
	}
	return nil
}
