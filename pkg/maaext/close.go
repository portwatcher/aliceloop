package maaext

import (
	"errors"
	"fmt"
	"time"

	"github.com/MaaXYZ/maa-framework-go/v4"
)

// closeGrace bounds how long Close waits for Maa's own in-flight work on an
// object before giving its Destroy up.
const closeGrace = 3 * time.Second

// destroyWhenIdle retries destroy while it reports maa.ErrInUse. A task
// that fails or is stopped leaves the controller's last screencap job, or a
// callback on the way back, in flight for about one frame, and the binding
// asks for a retry once that work ends (2026-10-28: two Genshin runs
// printed "object has an active call" on their failure path, the real
// error beside it). The last error is returned, named, when the grace
// period ends.
func destroyWhenIdle(what string, destroy func() error, grace time.Duration) error {
	const step = 20 * time.Millisecond
	deadline := time.Now().Add(grace)
	for {
		err := destroy()
		if err == nil {
			return nil
		}
		if !errors.Is(err, maa.ErrInUse) || time.Now().After(deadline) {
			return fmt.Errorf("destroy %s: %w", what, err)
		}
		time.Sleep(step)
	}
}

// closeController destroys Maa's controller, then closes the driver behind
// it (none when nil), which Maa's Destroy does not do. A controller that
// stays in use keeps its driver open: a call in flight still uses it.
func closeController(destroy func() error, driver *DriverController) error {
	if err := destroyWhenIdle("controller", destroy, closeGrace); err != nil {
		return err
	}
	if driver == nil {
		return nil
	}
	return driver.Close()
}
