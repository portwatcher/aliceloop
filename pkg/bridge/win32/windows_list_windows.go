//go:build windows

package win32

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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
	callback := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		if visible, _, _ := user.NewProc("IsWindowVisible").Call(hwnd); visible == 0 {
			return 1
		}
		var buf [1024]uint16
		n, _, _ := user.NewProc("GetWindowTextW").Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		text := syscall.UTF16ToString(buf[:n])
		if n == 0 || !strings.Contains(strings.ToLower(text), needle) {
			return 1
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
		return 1
	})
	user.NewProc("EnumWindows").Call(callback, 0)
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
	verb, _ := windows.UTF16PtrFromString(verbName)
	file, err := windows.UTF16PtrFromString(executable)
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(executable))
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2|4)
	if int32(hr) < 0 {
		return 0, fmt.Errorf("initialize the Windows shell: HRESULT %#x", hr)
	}
	defer ole.NewProc("CoUninitialize").Call()
	// SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC | SEE_MASK_FLAG_NO_UI; SW_SHOWNORMAL.
	info := shellExecuteInfo{Mask: 0x40 | 0x100 | 0x400, Verb: verb, File: file, Directory: dir, Show: 1}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return 0, fmt.Errorf("Windows administrator permission to start the game was declined")
		}
		return 0, fmt.Errorf("start %s: %w", executable, err)
	}
	if info.Process == 0 {
		return 0, nil
	}
	defer windows.CloseHandle(info.Process)
	pid, err := windows.GetProcessId(info.Process)
	return pid, err
}
