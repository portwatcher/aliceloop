//go:build windows

package map3d

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the console-less GUI build from flashing a console
// window for the Python process.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
