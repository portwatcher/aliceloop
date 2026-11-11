package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const controllerCleanupTimeout = 2 * time.Second

type controllerCallResult struct {
	response controllerResponse
	err      error
}

// Exactly one call owns the response reader. Cancellation writes a control
// packet after the initial write finishes, then drains both response and ACK.
// No subsequent call can observe a response belonging to its predecessor.
func (d *elevatedController) call(ctx context.Context, request controllerRequest) (controllerResponse, error) {
	d.gateOnce.Do(func() { d.gate = make(chan struct{}, 1) })
	select {
	case d.gate <- struct{}{}:
		defer func() { <-d.gate }()
	case <-ctx.Done():
		return controllerResponse{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return controllerResponse{}, err
	}
	if d.nextID == ^uint64(0) {
		return controllerResponse{}, d.protocolFailure(fmt.Errorf("controller request IDs exhausted"))
	}
	d.nextID++
	request.ID = d.nextID
	d.ledger.begin(request)
	written := make(chan error, 1)
	result := make(chan controllerCallResult, 1)
	go func() {
		err := writePacket(d.connection, request)
		written <- err
		var response controllerResponse
		if err == nil {
			err = readPacket(d.connection, &response, 192<<20)
		}
		if err == nil && response.Width > 0 && response.Height > 0 {
			response.raw, err = readFrame(d.connection, response.Width, response.Height, 192<<20)
		}
		result <- controllerCallResult{response, err}
	}()
	select {
	case r := <-result:
		if ctx.Err() != nil {
			return controllerResponse{}, d.cancelCall(ctx.Err(), request.ID, written, result, &r)
		}
		if err := checkControllerResponse(r, request.ID, "response"); err != nil {
			return controllerResponse{}, d.protocolFailure(err)
		}
		if r.response.Stopped && d.onStop != nil {
			d.stopOnce.Do(d.onStop)
		}
		if r.response.Error != "" {
			return r.response, fmt.Errorf("Windows controller: %s", r.response.Error)
		}
		d.ledger.settle(request)
		return r.response, nil
	case <-ctx.Done():
		return controllerResponse{}, d.cancelCall(ctx.Err(), request.ID, written, result, nil)
	}
}

func checkControllerResponse(r controllerCallResult, id uint64, kind string) error {
	if r.err != nil {
		return fmt.Errorf("Windows controller disconnected: %w", r.err)
	}
	if r.response.ID != id || r.response.Kind != kind {
		return fmt.Errorf("Windows controller response identity mismatch: want %s/%d, got %s/%d", kind, id, r.response.Kind, r.response.ID)
	}
	return nil
}

func (d *elevatedController) protocolFailure(err error) error {
	_ = d.connection.Close()
	return err
}

func (d *elevatedController) cancelCall(cause error, id uint64, written <-chan error, result <-chan controllerCallResult, completed *controllerCallResult) error {
	timeout := d.cleanupTimeout
	if timeout <= 0 {
		timeout = controllerCleanupTimeout
	}
	// Independent of the expired request, but bounded. A broken or unresponsive
	// worker loses the session; failure must never be mistaken for release ACK.
	if err := d.connection.SetDeadline(time.Now().Add(timeout)); err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	if err := <-written; err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	if err := writePacket(d.connection, controllerRequest{ID: id, Operation: "cancel"}); err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	var r controllerCallResult
	if completed != nil {
		r = *completed
	} else {
		r = <-result
	}
	if err := checkControllerResponse(r, id, "response"); err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	if r.response.Error != "" {
		cause = errors.Join(cause, fmt.Errorf("controller canceled operation: %s", r.response.Error))
	}
	var ack controllerResponse
	err := readPacket(d.connection, &ack, 64<<10)
	if err = checkControllerResponse(controllerCallResult{ack, err}, id, "cancel_ack"); err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	if ack.Error != "" {
		return errors.Join(cause, d.protocolFailure(fmt.Errorf("controller cancellation release failed: %s", ack.Error)))
	}
	d.ledger.clear() // the ACK says everything held was released
	if err := d.connection.SetDeadline(time.Time{}); err != nil {
		return errors.Join(cause, d.protocolFailure(err))
	}
	return cause
}
