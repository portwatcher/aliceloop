//go:build windows

package map3d

import (
	"os/exec"
	"strconv"
	"syscall"
)

// prepare keeps the console-less GUI build from flashing a console window
// for the Python process.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | syscall.CREATE_NEW_PROCESS_GROUP} // CREATE_NO_WINDOW
}

// killTree ends the process and its children: a virtual environment's
// python.exe is a launcher that runs the real interpreter as a child, which
// holds the GPU memory.
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
	return cmd.Process.Kill()
}
