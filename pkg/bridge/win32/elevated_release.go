package win32

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// The session remembers explicit key_down across requests as well as uncertain
// releases from a canceled hold or pointer operation. Only successful release
// clears this ledger; an operation's return alone is not a cancellation ACK.
type controllerHeldInputs struct {
	keys    map[string]bool
	pointer *controllerRequest
	text    bool
}

var errControllerReleaseUnsettled = errors.New("controller input release did not settle")

type controllerEmergencyRelease func(context.Context, []string, *controllerRequest, bool) error

func (h *controllerHeldInputs) begin(r controllerRequest) {
	if r.Operation == "text" && validateText(r.Text) == nil {
		h.text = true
	}
	if r.Operation == "key" || r.Operation == "key_down" {
		h.keys[strings.ToUpper(r.Key)] = true
	}
	if r.Operation == "tap" || r.Operation == "swipe" {
		copy := r
		h.pointer = &copy
	}
}
func (h *controllerHeldInputs) finish(r controllerRequest, success bool) {
	if !success {
		return
	}
	if r.Operation == "text" {
		h.text = false
	}
	if r.Operation == "key" || r.Operation == "key_up" {
		delete(h.keys, strings.ToUpper(r.Key))
	}
	if r.Operation == "tap" || r.Operation == "swipe" {
		h.pointer = nil
	}
}

func (h *controllerHeldInputs) release(driver bridge.TargetDriver, timeout time.Duration) error {
	return h.releaseUsing(driver, timeout, nil)
}

func (h *controllerHeldInputs) releaseUsing(driver bridge.TargetDriver, timeout time.Duration, emergency controllerEmergencyRelease) error {
	var keys []string
	for key := range h.keys {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var pointer *controllerRequest
	if h.pointer != nil {
		copy := *h.pointer
		pointer = &copy
	}
	if len(keys) == 0 && pointer == nil && !h.text {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		if emergency != nil {
			done <- emergency(ctx, keys, pointer, h.text)
			return
		}
		var failures []error
		if h.text {
			if releaser, ok := driver.(interface{ releaseControllerText(context.Context) error }); ok {
				failures = append(failures, releaser.releaseControllerText(ctx))
			} else {
				failures = append(failures, fmt.Errorf("controller cannot confirm text key release"))
			}
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				failures = append(failures, err)
				break
			}
			if toggles, ok := driver.(bridge.KeyToggle); ok {
				failures = append(failures, toggles.KeyUp(ctx, key))
			} else {
				failures = append(failures, fmt.Errorf("controller cannot confirm release of %s", key))
			}
		}
		if pointer != nil {
			if p, ok := driver.(interface {
				releaseControllerPointer(context.Context, controllerRequest) error
			}); ok {
				failures = append(failures, p.releaseControllerPointer(ctx, *pointer))
			} else {
				failures = append(failures, fmt.Errorf("controller cannot confirm pointer release"))
			}
		}
		done <- errors.Join(failures...)
	}()
	select {
	case err := <-done:
		if err == nil {
			clear(h.keys)
			h.pointer = nil
			h.text = false
		}
		return err
	case <-ctx.Done():
		return errors.Join(errControllerReleaseUnsettled, ctx.Err())
	}
}
