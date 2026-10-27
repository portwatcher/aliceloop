//go:build windows

package win32

import (
	"context"
	"fmt"
	"time"
	"unsafe"
)

// Activate brings hwnd to the foreground. Windows lets a process take the
// foreground only if it received the last input event, and that holds for
// an elevated helper too: a helper started for an earlier run cannot take
// the foreground back once the owner switched windows. A synthetic Alt
// tap, delivered to the current foreground window before the switch, makes
// this process the last input's recipient; the game receives no key.
func Activate(hwnd uintptr) error {
	if hwnd == 0 {
		return fmt.Errorf("window is not connected")
	}
	// A minimized window can be the foreground window and still show
	// nothing; restore it first.
	if iconic, _, _ := user.NewProc("IsIconic").Call(hwnd); iconic != 0 {
		user.NewProc("ShowWindow").Call(hwnd, 9) // SW_RESTORE
	}
	if inputWindowForeground(hwnd) {
		return nil
	}
	const vkMenu, keyUp = 0x12, 0x0002
	for _, flags := range []uint32{0, keyUp} {
		in := keyboardEvent(keyboardInput{VK: vkMenu, Flags: flags})
		if err := sendSystemInput(&in); err != nil {
			return err
		}
	}
	user.NewProc("SetForegroundWindow").Call(hwnd)
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if inputWindowForeground(hwnd) {
			return nil
		}
	}
	return fmt.Errorf("Windows kept another window in the foreground")
}

// RestoreMinimized activates the titled window when it is minimized: a
// minimized window has no client area to capture ("invalid dimensions"),
// and a capture-only run sends no input that would restore it. It reports
// whether the window was minimized. Windows refuses the restore of an
// elevated window from an unelevated process; the elevated helper restores
// such a window itself before it captures (restoreMinimized).
func RestoreMinimized(title string) (bool, error) {
	h, err := FindWindow(title)
	if err != nil {
		return false, err
	}
	if iconic, _, _ := user.NewProc("IsIconic").Call(h); iconic == 0 {
		return false, nil
	}
	return true, Activate(h)
}

// restoreMinimized restores hwnd when it is minimized and waits, within
// ctx and about a second, until it has a client area again.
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
