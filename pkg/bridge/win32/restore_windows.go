//go:build windows

package win32

import (
	"context"
	"time"
	"unsafe"
)

// restoreMinimized restores hwnd when it is minimized and waits, within
// ctx and about a second, until it has a client area again. A minimized
// window has no client area to capture, and a full-screen game minimizes
// itself whenever it loses the foreground. Windows refuses the restore of
// an elevated window from an unelevated process, so the elevated helper
// does this itself before it captures.
func restoreMinimized(ctx context.Context, hwnd uintptr) {
	if iconic, _, _ := user.NewProc("IsIconic").Call(hwnd); iconic == 0 {
		return
	}
	user.NewProc("ShowWindow").Call(hwnd, 9) // SW_RESTORE
	for deadline := time.Now().Add(1200 * time.Millisecond); time.Now().Before(deadline) && ctx.Err() == nil; time.Sleep(50 * time.Millisecond) {
		var r rect
		if ok, _, _ := user.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 && r.Right-r.Left > 0 && r.Bottom-r.Top > 0 {
			return
		}
	}
}
