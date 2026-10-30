package maabackend

import (
	"context"
	"fmt"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
)

// Every Maa operation ends in a native wait (MaaControllerWait,
// MaaTaskerWait, MaaResourceWait) that knows nothing of a context, and a
// custom controller's callbacks run on Maa's own threads. So the backend
// runs each operation on its own goroutine and stops waiting for it when
// the tool's context ends (the console's 停止, Ctrl-C, the cook's timeout)
// or when the operation's bound passes. An abandoned operation keeps
// running: its goroutine, and with it the workbench, Maa's worker thread
// and whatever the native call holds, stay until it returns, or until the
// process exits when it never does. That leak is the price of a stop that
// works; until the operation returns, every later call is refused with
// harness.ErrBackendBusy instead of racing it, and Close releases the
// workbench only once it has returned.

// Default bounds of one backend operation.
const (
	// DefaultConnectTimeout bounds Connect: finding the window, opening
	// the workbench (resource, controller, tasker) and the first capture.
	// It covers the elevated helper's permission prompt, which Windows
	// declines by itself after about two minutes.
	DefaultConnectTimeout = 3 * time.Minute
	// DefaultCallTimeout bounds a capture, an input, a recognition and a
	// reload, the OCR model's first load included.
	DefaultCallTimeout = 2 * time.Minute
)

// inflight is the operation running in native code, nil when idle; done
// is closed when it returns.
type inflight struct {
	what  string
	since time.Time
	done  chan struct{}
}

func (op *inflight) running() bool {
	if op == nil {
		return false
	}
	select {
	case <-op.done:
		return false
	default:
		return true
	}
}

// enter claims the backend for one operation, or refuses while an
// abandoned one is still running.
func (b *Backend) enter(what string) (*inflight, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.op.running() {
		return nil, fmt.Errorf("%w: %s, abandoned %s ago, has not returned", harness.ErrBackendBusy, b.op.what, time.Since(b.op.since).Round(time.Second))
	}
	b.op = &inflight{what: what, since: time.Now(), done: make(chan struct{})}
	return b.op, nil
}

// native runs f on its own goroutine and returns its result, ctx's error
// when ctx ends first, or harness.ErrBackendTimeout after limit (none when
// limit <= 0). f must not be run elsewhere while it may still be running.
func native[T any](ctx context.Context, b *Backend, what string, limit time.Duration, f func() (T, error)) (T, error) {
	var zero T
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	op, err := b.enter(what)
	if err != nil {
		return zero, err
	}
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer close(op.done)
		v, err := f()
		ch <- result{v, err}
	}()
	var expired <-chan time.Time
	if limit > 0 {
		t := time.NewTimer(limit)
		defer t.Stop()
		expired = t.C
	}
	select {
	case r := <-ch:
		return r.v, r.err
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-expired:
		return zero, fmt.Errorf("%w: %s did not return within %s and was abandoned", harness.ErrBackendTimeout, what, limit)
	}
}

func nativeErr(ctx context.Context, b *Backend, what string, limit time.Duration, f func() error) error {
	_, err := native(ctx, b, what, limit, func() (struct{}, error) { return struct{}{}, f() })
	return err
}

func (b *Backend) connectTimeout() time.Duration {
	if b.ConnectTimeout != 0 {
		return b.ConnectTimeout
	}
	return DefaultConnectTimeout
}

func (b *Backend) callTimeout() time.Duration {
	if b.CallTimeout != 0 {
		return b.CallTimeout
	}
	return DefaultCallTimeout
}
