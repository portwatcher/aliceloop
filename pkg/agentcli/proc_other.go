//go:build !windows

package agentcli

import (
	"os/exec"
	"syscall"
)

// prepare puts the CLI in its own process group and ends the group when
// the turn's context ends, so node and the agent's children go with it.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return cmd.Process.Kill()
	}
}
