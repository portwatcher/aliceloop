package bridge

import (
	"context"
	"fmt"
)

// KeyTapPulseMS is the finite pulse used by the optional key batch capability.
// Each pulse ends before the next interval; no held input crosses a batch.
const KeyTapPulseMS = 40

// TimedKeyTapBatch optionally transports repeated taps of one key together.
// intervalsMS contains the released-key waits between taps. Implementations
// must validate the total pulse plus wait time, bound execution to one second,
// honor cancellation, and confirm cleanup before reporting success. This does
// not provide intermediate visual checks: callers must check fresh observations
// before and after the batch. Failed batches must never be replayed.
type TimedKeyTapBatch interface {
	TimedKeyTapBatch(ctx context.Context, key string, intervalsMS []int) error
}

// KeyTapBatchDuration validates size and timing without overflow. Key syntax is
// validated by the implementing driver using its normal primitive validation.
func KeyTapBatchDuration(intervalsMS []int) (int, error) {
	if len(intervalsMS) < 1 || len(intervalsMS) >= MaxTimedInputMS/KeyTapPulseMS {
		return 0, fmt.Errorf("key batch requires 2 to %d finite taps", MaxTimedInputMS/KeyTapPulseMS)
	}
	total := KeyTapPulseMS * (len(intervalsMS) + 1)
	for _, ms := range intervalsMS {
		if ms < 0 || ms > MaxTimedInputMS-total {
			return 0, fmt.Errorf("key batch exceeds %dms or has a negative interval", MaxTimedInputMS)
		}
		total += ms
	}
	return total, nil
}
