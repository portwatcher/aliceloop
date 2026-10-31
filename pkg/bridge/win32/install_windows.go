//go:build windows

package win32

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// InstallInputDriver runs the verified official installer through the same
// ShellExecuteEx/UAC launcher as the target helper. It never restarts Windows.
// Once Windows starts installing a system driver, let it finish even if the
// app is closed; killing it could leave a partial system installation.
func InstallInputDriver(ctx context.Context, installer string) error {
	if err := ctx.Err(); err != nil {
		os.Remove(installer)
		return err
	}
	result := make(chan error, 1)
	go func() {
		verb := "runas"
		if ProcessElevated() {
			verb = "open"
		}
		process, err := launchShell(installer, filepath.Dir(installer), []string{"/install"}, verb, 0)
		if err != nil {
			os.Remove(installer)
			result <- err
			return
		}
		defer windows.CloseHandle(process)
		defer os.Remove(installer)
		state, err := windows.WaitForSingleObject(process, windows.INFINITE)
		if err != nil {
			result <- err
			return
		}
		if state != windows.WAIT_OBJECT_0 {
			result <- fmt.Errorf("unexpected driver installer wait state: %d", state)
			return
		}
		var code uint32
		if err := windows.GetExitCodeProcess(process, &code); err != nil {
			result <- err
			return
		}
		if code != 0 {
			result <- fmt.Errorf("Interception installer exited with code %d", code)
			return
		}
		result <- nil
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
