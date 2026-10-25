package console

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var _ bridge.TimedKeyTapBatch = (*Driver)(nil)

// TimedKeyTapBatch sends only finite pulses and released-key waits. The same
// retained controller runs them in order without a reconnect or intermediate
// HTTP capture. The caller owns the fresh before/after visual safety checks.
func (d *Driver) TimedKeyTapBatch(ctx context.Context, key string, intervalsMS []int) error {
	if _, err := bridge.KeyTapBatchDuration(intervalsMS); err != nil {
		return err
	}
	pulse := recipe.Step{Action: "key_hold", Key: key, DurationMS: bridge.KeyTapPulseMS, Timing: "exact"}
	if key == "" {
		return fmt.Errorf("key batch requires an explicit key")
	}
	if err := pulse.Validate(); err != nil {
		return err
	}
	steps := []recipe.Step{pulse}
	for _, ms := range intervalsMS {
		if ms > 0 {
			steps = append(steps, recipe.Step{Action: "wait", DurationMS: ms, Timing: "exact"})
		}
		steps = append(steps, pulse)
	}
	d.opMu.Lock()
	defer d.opMu.Unlock()
	d.mu.Lock()
	lifetime, connected := d.ctx, d.cancel != nil
	d.mu.Unlock()
	if !connected {
		return fmt.Errorf("console controller is not connected")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	_, _, err := d.runSteps(ctx, steps, true)
	return err
}

// watchInputDeadline uses the server's own task tick timestamp, immediately
// before its execution. Request/capture setup does not consume the input window,
// and a delayed WS delivery cannot extend it. Completion stops the input timer;
// the separate terminal cleanup handshake is still mandatory. This is a normal
// cancellation deadline, not a real-time operating-system scheduling guarantee.
func (o *diagnostics) watchInputDeadline(ctx context.Context, cancel context.CancelCauseFunc) func() {
	watchCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		startup := time.NewTimer(bridge.MaxTimedInputMS * time.Millisecond)
		defer startup.Stop()
		select {
		case <-o.tick:
		case <-startup.C:
			cancel(fmt.Errorf("key batch lacks a timely observed start: %w", context.DeadlineExceeded))
			return
		case <-o.done:
			cancel(fmt.Errorf("key batch lost its diagnostic stream"))
			return
		case <-watchCtx.Done():
			return
		}
		o.mu.Lock()
		tickTime := o.tickTime
		o.mu.Unlock()
		if tickTime.IsZero() || tickTime.After(time.Now()) {
			cancel(fmt.Errorf("key batch has an invalid observed start time"))
			return
		}
		deadline := tickTime.Add(bridge.MaxTimedInputMS * time.Millisecond)
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		select {
		case <-o.inputFinished:
			if err := o.batchInputTiming(); err != nil {
				cancel(err)
			}
			return
		case <-timer.C:
			cancel(fmt.Errorf("key batch input deadline: %w", context.DeadlineExceeded))
		case <-o.done:
			cancel(fmt.Errorf("key batch lost its diagnostic stream"))
		case <-watchCtx.Done():
		}
	}()
	return func() { stop(); <-done }
}

func (o *diagnostics) batchInputTiming() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.tickTime.IsZero() || o.tickTime.After(time.Now()) || o.finished.Time.Sub(o.tickTime) > bridge.MaxTimedInputMS*time.Millisecond {
		return fmt.Errorf("key batch input deadline: %w", context.DeadlineExceeded)
	}
	return nil
}

func (o *diagnostics) confirmBatchCleanup() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case <-o.terminal:
		return nil // Any terminal error remains attached by runSteps diagnostics.
	case <-o.done:
		return fmt.Errorf("key batch cleanup unconfirmed: diagnostic stream ended")
	case <-ctx.Done():
		return fmt.Errorf("key batch cleanup unconfirmed: %w", ctx.Err())
	}
}

func batchContextError(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(err, cause) {
		return errors.Join(err, cause)
	}
	return err
}
