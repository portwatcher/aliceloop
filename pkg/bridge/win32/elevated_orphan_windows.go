//go:build windows

package win32

import (
	"errors"

	"golang.org/x/sys/windows"
)

// watchHelperExit calls the controller's helperExited when the helper
// process ends, on a duplicate of its handle (reap closes the original).
// Without a duplicate the run learns of a dead helper only at its next
// call, and a key_down it left would stay down until then.
func watchHelperExit(process windows.Handle, c *elevatedController) {
	self := windows.CurrentProcess()
	var watched windows.Handle
	if err := windows.DuplicateHandle(self, process, self, &watched, windows.SYNCHRONIZE, false, 0); err != nil {
		return // the call's disconnect error still reports a dead helper
	}
	go func() {
		defer windows.CloseHandle(watched)
		windows.WaitForSingleObject(watched, windows.INFINITE)
		c.helperExited()
	}()
}

// releaseThroughInterception sends key-ups (and a left-button up) from
// the run's own process. Interception writes at the device level, below
// UIPI, so an unelevated process can release a key the elevated helper
// pressed into an elevated game. The connection is opened only now, when
// the helper is gone and its own device handles with it.
func releaseThroughInterception(keys []string, pointer bool) error {
	input, err := openInterception()
	if err != nil {
		return err
	}
	var failures []error
	for _, key := range keys {
		vk, err := KeyCode(key)
		if err == nil {
			var in keyboardInput
			if in, err = keyboardScanCode(vk); err == nil {
				in.Flags |= keyUp
				err = input.sendKey(in)
			}
		}
		failures = append(failures, err)
	}
	if pointer {
		failures = append(failures, input.sendMouse(mouseInput{State: mouseButtonFlag(1, true)}))
	}
	return errors.Join(append(failures, input.Close())...)
}
