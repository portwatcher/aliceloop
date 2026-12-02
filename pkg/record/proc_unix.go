//go:build unix

package record

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup starts ffmpeg in a process group of its own: the
// terminal's SIGINT goes to the foreground group, the recorder, which then
// ends ffmpeg's input itself.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
