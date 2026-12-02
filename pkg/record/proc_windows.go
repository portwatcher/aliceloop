//go:build windows

package record

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup starts ffmpeg in a process group of its own, which has
// Ctrl+C disabled: the console's Ctrl+C reaches only the recorder, which
// then ends ffmpeg's input itself.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
