package launch

import (
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
)

// Native is the running operating system. On Windows the window search is
// pkg/bridge/win32's and the start goes through ShellExecuteEx (the runas
// verb for an elevated game when this process is not elevated); elsewhere
// the start is a plain exec and there is no window search.
func Native() System { return native{} }

type native struct{}

func (native) Windows(title string) ([]Window, error) {
	if runtime.GOOS != "windows" {
		return nil, ErrUnsupported
	}
	ws, err := win32.ListWindows(title)
	out := make([]Window, len(ws))
	for i, w := range ws {
		out[i] = Window{Handle: w.Handle, Title: w.Title, PID: w.PID, Process: w.Process, Width: w.Width, Height: w.Height, Minimized: w.Minimized}
	}
	return out, err
}

func (native) Start(executable string, elevate bool) (uint32, error) {
	if runtime.GOOS == "windows" {
		return win32.StartProcess(executable, elevate)
	}
	cmd := exec.Command(executable)
	cmd.Dir = filepath.Dir(executable)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := uint32(cmd.Process.Pid)
	return pid, cmd.Process.Release()
}

func (native) Elevated() bool { return win32.ProcessElevated() }
