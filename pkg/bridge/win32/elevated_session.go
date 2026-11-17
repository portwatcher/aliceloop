package win32

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func serveController(ctx context.Context, connection net.Conn, driver bridge.TargetDriver, validate func() error) error {
	return serveControllerSession(ctx, connection, driver, validate, controllerCleanupTimeout)
}

func serveControllerSession(parent context.Context, connection net.Conn, driver bridge.TargetDriver, validate func() error, timeout time.Duration) (err error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	requests := make(chan controllerRequest)
	go func() {
		defer cancel() // Parent EOF also interrupts an in-flight key hold.
		for {
			var r controllerRequest
			if readPacket(connection, &r, 64<<10) != nil {
				return
			}
			select {
			case requests <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	var lastID uint64
	var active context.CancelFunc
	var activeRequest controllerRequest
	var pendingCancel bool
	var lastOperationErr error
	var result <-chan controllerResponse
	held := controllerHeldInputs{keys: map[string]bool{}}
	// The stop key: from its press on, the operation in progress is
	// cancelled, held input released and every further input refused.
	var stopSignal <-chan struct{}
	if d, ok := driver.(interface{ stopKeySignal() <-chan struct{} }); ok {
		stopSignal = d.stopKeySignal()
	}
	stopped := false
	// a glide moves the mouse on its own goroutine: the stop key and the
	// session's end drop what is left of it
	stopGlide := func() {
		if g, ok := driver.(interface{ stopGlide() }); ok {
			g.stopGlide()
		}
	}
	defer stopGlide()
	var emergency controllerEmergencyRelease
	if d, ok := driver.(interface {
		controllerEmergencyRelease() controllerEmergencyRelease
	}); ok {
		emergency = d.controllerEmergencyRelease()
	}
	defer func() {
		cancel()
		_ = connection.Close()
		if active != nil {
			active()
		}
		// Join before touching the driver's mutable state. Native capture may
		// block in the OS; it must never race Close resetting hwnd/other fields.
		if result != nil {
			timer := time.NewTimer(timeout)
			select {
			case <-result:
			case <-timer.C:
				err = errors.Join(err, fmt.Errorf("controller operation did not settle before session exit"))
				if emergency != nil {
					err = errors.Join(err, held.releaseUsing(driver, timeout, emergency))
				}
				// Only the pre-bound, state-independent release path is safe.
				// The helper returns/exits; it does not retain or ACK this session.
				return
			}
			timer.Stop()
		}
		if errors.Is(err, errControllerReleaseUnsettled) {
			return
		}
		err = errors.Join(err, held.release(driver, timeout))
		if !errors.Is(err, errControllerReleaseUnsettled) {
			err = errors.Join(err, driver.Close())
		}
	}()
	write := func(response controllerResponse) error {
		if err := connection.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
			return err
		}
		if err := writePacket(connection, response); err != nil {
			return err
		}
		if response.Width > 0 && response.Height > 0 {
			return writeFrame(connection, response.raw)
		}
		return nil
	}
	acknowledge := func() error {
		releaseErr := held.release(driver, timeout)
		releaseErr = errors.Join(releaseErr, validate())
		if lastOperationErr != nil && !onlyControllerCancellation(lastOperationErr) {
			releaseErr = errors.Join(lastOperationErr, releaseErr)
		}
		response := controllerResponse{ID: lastID, Kind: "cancel_ack"}
		if releaseErr != nil {
			response.Error = releaseErr.Error()
		}
		if err := write(response); err != nil {
			return errors.Join(releaseErr, err)
		}
		return releaseErr
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stopSignal:
			stopSignal, stopped = nil, true
			stopGlide()
			if active != nil {
				active()
			} else if err := held.release(driver, timeout); err != nil {
				return err
			}
		case r := <-requests:
			if r.Operation == "cancel" {
				if r.ID == 0 || r.ID != lastID || pendingCancel {
					return fmt.Errorf("invalid controller cancellation identity")
				}
				pendingCancel = true
				if active != nil {
					active()
				} else {
					if err := acknowledge(); err != nil {
						return err
					}
					pendingCancel = false
				}
				continue
			}
			if active != nil || pendingCancel || r.ID == 0 || lastID == ^uint64(0) || r.ID != lastID+1 || (lastID == 0 && r.Operation != "ready") {
				return fmt.Errorf("controller requires ready handshake and serial request IDs")
			}
			if err := validate(); err != nil {
				return err
			}
			lastID, activeRequest = r.ID, r
			if stopped && controllerInputOperation(r.Operation) {
				if err := write(controllerResponse{ID: lastID, Kind: "response", Error: "stopped by the stop key", Stopped: true}); err != nil {
					return err
				}
				continue
			}
			operationCtx, operationCancel := context.WithCancel(ctx)
			active = operationCancel
			held.begin(r)
			done := make(chan controllerResponse, 1)
			result = done
			go func() { done <- recoveredOperation(operationCtx, driver, r) }()
		case response := <-result:
			active()
			active, result = nil, nil
			lastOperationErr = response.operationErr
			held.finish(activeRequest, response.Error == "")
			if stopped && response.Error == "" && controllerInputOperation(activeRequest.Operation) {
				// The stop came while this input was on its way: whatever
				// it pressed is released below and the parent told so.
				response.Error = "stopped by the stop key"
			}
			var releaseErr error
			// After a stop every held input is released once the operation
			// in flight settles, whatever its outcome: an operation that
			// ignores its context (a capture) still succeeds, and nothing
			// else would let go of a key_down before the parent closes.
			if (response.Error != "" || stopped) && !pendingCancel {
				releaseErr = held.release(driver, timeout)
				if releaseErr != nil {
					response.Error = errors.Join(lastOperationErr, releaseErr).Error()
				}
			}
			response.ID, response.Kind, response.Stopped = lastID, "response", stopped
			if err := write(response); err != nil {
				return errors.Join(releaseErr, err)
			}
			if releaseErr != nil {
				return releaseErr
			}
			if pendingCancel {
				if err := acknowledge(); err != nil {
					return err
				}
				pendingCancel = false
			}
		}
	}
}

// recoveredOperation runs one operation and turns its panic into an
// error response: a panic in a goroutine of its own would end the helper
// at once, past every release, with the keys it pressed still down
// system-wide. As an error the session releases them and goes on.
func recoveredOperation(ctx context.Context, driver bridge.TargetDriver, r controllerRequest) (response controllerResponse) {
	defer func() {
		if p := recover(); p != nil {
			err := fmt.Errorf("controller operation %s panicked: %v", r.Operation, p)
			response = controllerResponse{Error: err.Error(), operationErr: err}
		}
	}()
	return controllerOperation(ctx, driver, r)
}

// controllerInputOperation reports whether an operation sends input to
// the target; releases (key_up) and observation stay allowed after a stop.
func controllerInputOperation(op string) bool {
	switch op {
	case "text", "tap", "swipe", "key", "key_down", "mouse", "glide", "wheel", "stop_app":
		return true
	}
	return false
}

func onlyControllerCancellation(err error) bool {
	if err == context.Canceled || err == context.DeadlineExceeded {
		return true
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		all := joined.Unwrap()
		if len(all) == 0 {
			return false
		}
		for _, e := range all {
			if !onlyControllerCancellation(e) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return onlyControllerCancellation(wrapped.Unwrap())
	}
	return false
}
