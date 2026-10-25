package win32

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Polling keeps capture available on the same authenticated connection. A
// bounded queue fails closed on overflow rather than silently losing a route.
const maxRecordingEvents = 16384

type controllerRecording struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	started time.Time
	events  []bridge.InputEvent
	err     error
}

func (r *controllerRecording) stop() {
	if r.cancel != nil {
		r.cancel()
		<-r.done
	}
}

func (r *controllerRecording) operation(ctx context.Context, driver bridge.TargetDriver, request controllerRequest) controllerResponse {
	switch request.Operation {
	case "record_start":
		if r.cancel != nil {
			return controllerResponse{Error: "input recording already started"}
		}
		if _, err := KeyCode(request.Key); err != nil {
			return controllerResponse{Error: err.Error()}
		}
		recorder, ok := driver.(bridge.InputRecorder)
		if !ok {
			return controllerResponse{Error: "controller does not support input recording"}
		}
		// The CLI supplies its shorter timeout; disconnect also cancels this
		// context. Never leave an unattended privileged recorder indefinitely.
		run, cancel := context.WithTimeout(ctx, time.Hour)
		r.cancel, r.done, r.started = cancel, make(chan struct{}), time.Now()
		go func() {
			defer close(r.done)
			err := recorder.RecordInput(run, request.Key, func(event bridge.InputEvent) {
				r.mu.Lock()
				defer r.mu.Unlock()
				if r.err != nil {
					return
				}
				if len(r.events) >= maxRecordingEvents {
					r.err = fmt.Errorf("input recording overflow; tape is incomplete")
					cancel()
					return
				}
				// Both processes use this host's clock. Timestamp delivery at
				// the Raw Input callback, before queue/poll/capture latency.
				event.At = time.Since(r.started)
				r.events = append(r.events, event)
			})
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.err == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				r.err = err
			}
		}()
		return controllerResponse{RecordingStarted: r.started}
	case "record_poll", "record_stop":
		if r.cancel == nil {
			return controllerResponse{Error: "input recording has not started"}
		}
		if request.Operation == "record_stop" {
			r.stop()
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		response := controllerResponse{Events: r.events}
		r.events = nil
		select {
		case <-r.done:
			response.RecordingDone = true
		default:
		}
		if r.err != nil {
			response.RecordingError = r.err.Error()
		}
		return response
	default:
		return controllerResponse{Error: "unknown input recording operation"}
	}
}

func (d *elevatedController) RecordInput(ctx context.Context, stopKey string, emit func(bridge.InputEvent)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	started := time.Now()
	// A normal recording timeout must drain the last batch without severing
	// capture's shared connection. Each protocol operation has its own bound.
	call := func(operation string) (controllerResponse, error) {
		requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return d.call(requestCtx, controllerRequest{Operation: operation, Key: stopKey})
	}
	response, err := call("record_start")
	if err != nil {
		return err
	}
	offset := response.RecordingStarted.Sub(started)
	for {
		operation := "record_poll"
		if ctx.Err() != nil {
			operation = "record_stop"
		}
		response, err = call(operation)
		if err != nil {
			return err
		}
		for _, event := range response.Events {
			event.At += offset
			emit(event)
		}
		if response.RecordingError != "" {
			return fmt.Errorf("Windows input recording: %s", response.RecordingError)
		}
		if response.RecordingDone {
			return ctx.Err()
		}
		bridge.Wait(ctx, 50*time.Millisecond)
	}
}
