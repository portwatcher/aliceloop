//go:build !windows

package stopkey

import "errors"

// watch has no system-wide hotkey off Windows; Ctrl-C still stops a run.
func watch(Key, func()) (func(), error) {
	return func() {}, errors.New("no system-wide hotkey on this platform")
}

func pollState(Key) state { return state{} }
