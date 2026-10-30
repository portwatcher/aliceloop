//go:build windows

package win32

import (
	"sync"
	"syscall"
	"unsafe"
)

// One callback serves every window enumeration. syscall.NewCallback never
// frees a callback and a process gets about 2000 of them, so a callback
// per search (find_window looks every two seconds, the console's window
// list on each refresh) would end the process with "too many callback
// functions".
var enumState struct {
	sync.Mutex
	visit func(hwnd uintptr) bool
}

var enumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	if enumState.visit(hwnd) {
		return 1
	}
	return 0
})

// enumWindows calls visit for each top-level window, front to back, until
// visit returns false.
func enumWindows(visit func(hwnd uintptr) bool) {
	enumState.Lock()
	defer enumState.Unlock()
	enumState.visit = visit
	defer func() { enumState.visit = nil }()
	user.NewProc("EnumWindows").Call(enumCallback, 0)
}

// windowText is hwnd's title. InternalGetWindowText reads the stored text
// and never sends a message, where GetWindowTextW sends WM_GETTEXT to the
// windows of this process (the console's own desktop window) and waits as
// long as their thread does not answer.
func windowText(hwnd uintptr) string {
	var buf [1024]uint16
	n, _, _ := user.NewProc("InternalGetWindowText").Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}
