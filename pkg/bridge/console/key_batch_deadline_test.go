package console

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestKeyBatchDelayedTickDoesNotRestartInputWindow(t *testing.T) {
	o := &diagnostics{tick: make(chan struct{}), done: make(chan struct{}), inputFinished: make(chan struct{}), tickTime: time.Now().Add(-1100 * time.Millisecond)}
	close(o.tick)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stop := o.watchInputDeadline(ctx, cancel, time.Second)
	defer stop()
	select {
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
			t.Fatal(context.Cause(ctx))
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("delayed tick extended input window")
	}
}

func TestKeyBatchLateFinishedCannotHideOverrun(t *testing.T) {
	start := time.Now().Add(-2 * time.Second)
	o := &diagnostics{tickTime: start, finished: finishReceipt{Time: start.Add(1001 * time.Millisecond)}}
	if err := o.batchInputTiming(time.Second); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("late finish accepted: %v", err)
	}
}
