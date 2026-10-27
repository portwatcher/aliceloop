//go:build windows

package win32

import (
	"context"
	"fmt"

	"golang.org/x/sys/windows"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// StopApp terminates the target window's process. An elevated game is
// terminated by the elevated helper; the parent process may not open it.
func (d *Driver) StopApp(ctx context.Context) error {
	if d.remote != nil {
		if s, ok := d.remote.(bridge.AppStopper); ok {
			return s.StopApp(ctx)
		}
		return fmt.Errorf("%s cannot stop the target", d.remote.Name())
	}
	if d.hwnd == 0 {
		return fmt.Errorf("window is not connected")
	}
	return terminateWindowProcess(d.hwnd)
}

func terminateWindowProcess(hwnd uintptr) error {
	pid, err := windowProcess(hwnd)
	if err != nil {
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("open process %d to terminate it: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 0)
}
