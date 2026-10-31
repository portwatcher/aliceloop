//go:build windows

package win32

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ListWindows lists the visible top-level windows whose title contains
// title, ignoring case, front to back.
func ListWindows(title string) ([]WindowInfo, error) {
	if strings.TrimSpace(title) == "" {
		return nil, fmt.Errorf("window_title is required")
	}
	needle := strings.ToLower(title)
	var out []WindowInfo
	enumWindows(func(hwnd uintptr) bool {
		if visible, _, _ := user.NewProc("IsWindowVisible").Call(hwnd); visible == 0 {
			return true
		}
		text := windowText(hwnd)
		if text == "" || !strings.Contains(strings.ToLower(text), needle) {
			return true
		}
		w := WindowInfo{Handle: hwnd, Title: text}
		if pid, err := windowProcess(hwnd); err == nil {
			w.PID, w.Process = pid, processName(pid)
		}
		iconic, _, _ := user.NewProc("IsIconic").Call(hwnd)
		w.Minimized = iconic != 0
		var r rect
		if ok, _, _ := user.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 {
			w.Width, w.Height = int(r.Right-r.Left), int(r.Bottom-r.Top)
		}
		out = append(out, w)
		return true
	})
	return out, nil
}

// processName is the executable file name of pid. Limited query access is
// granted for elevated processes too.
func processName(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	path := make([]uint16, 32768)
	n := uint32(len(path))
	if windows.QueryFullProcessImageName(p, 0, &path[0], &n) != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(path[:n]))
}

// ProcessElevated reports whether this process runs as administrator.
func ProcessElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// StartProcess starts executable in its own directory through
// ShellExecuteEx, as Explorer would: with elevate the runas verb asks for
// administrator permission (Windows' own prompt, declined when nobody
// answers it within about two minutes), otherwise the open verb, which
// prompts only when the executable's manifest demands administrator rights.
// The process is not tied to this one.
func StartProcess(executable string, elevate bool) (uint32, error) {
	verbName := "open"
	if elevate {
		verbName = "runas"
	}
	process, err := launchShell(executable, filepath.Dir(executable), nil, verbName, 1)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(process)
	return windows.GetProcessId(process)
}
