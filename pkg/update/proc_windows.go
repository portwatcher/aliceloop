//go:build windows

package update

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps gh's console window from flashing up under the
// desktop GUI.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
