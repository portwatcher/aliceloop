//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	inputKeyboard   = 1
	keyExtended     = 0x0001
	keyUp           = 0x0002
	keyScanCode     = 0x0008
	mapVKToScanCode = 4 // MAPVK_VK_TO_VSC_EX preserves the extended-key prefix.
)

type mouseInput struct {
	DX, DY                 int32
	MouseData, Flags, Time uint32
	ExtraInfo              uintptr
}

type keyboardInput struct {
	VK, Scan    uint16
	Flags, Time uint32
	ExtraInfo   uintptr
}

// INPUT contains a union whose largest member is MOUSEINPUT, even for keyboard
// events. Using KEYBDINPUT alone would pass the wrong cbSize to SendInput.
type systemInput struct {
	Type uint32
	Data mouseInput
}

func keyboardEvent(key keyboardInput) systemInput {
	in := systemInput{Type: inputKeyboard}
	*(*keyboardInput)(unsafe.Pointer(&in.Data)) = key
	return in
}

func sendSystemInput(in *systemInput) error {
	n, _, err := user.NewProc("SendInput").Call(1, uintptr(unsafe.Pointer(in)), unsafe.Sizeof(*in))
	if n != 1 {
		return fmt.Errorf("SendInput did not accept input (check target focus and Windows permission): %w", err)
	}
	return nil
}

func isMouseButtonVK(vk int) bool {
	return vk == 1 || vk == 2 || vk == 4
}

func mouseButtonFlag(vk int, up bool) uint32 {
	switch vk {
	case 1:
		if up {
			return 0x0004
		}
		return 0x0002
	case 2:
		if up {
			return 0x0010
		}
		return 0x0008
	case 4:
		if up {
			return 0x0040
		}
		return 0x0020
	default:
		return 0
	}
}

func sendKeyboardInput(key keyboardInput) error {
	if isMouseButtonVK(int(key.VK)) {
		in := systemInput{Type: 0, Data: mouseInput{Flags: mouseButtonFlag(int(key.VK), key.Flags&keyUp != 0)}}
		return sendSystemInput(&in)
	}
	in := keyboardEvent(key)
	return sendSystemInput(&in)
}

type point struct{ X, Y int32 }

// moveCursorToClient places the system cursor at a client pixel of hwnd.
func moveCursorToClient(hwnd uintptr, x, y int) error {
	pt := point{X: int32(x), Y: int32(y)}
	if ok, _, err := user.NewProc("ClientToScreen").Call(hwnd, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return fmt.Errorf("ClientToScreen: %w", err)
	}
	if ok, _, err := user.NewProc("SetCursorPos").Call(uintptr(pt.X), uintptr(pt.Y)); ok == 0 {
		return fmt.Errorf("SetCursorPos: %w", err)
	}
	return nil
}

func sendForegroundClick(ctx context.Context, hwnd uintptr, x, y int) error {
	return focusedInput(ctx, func() error { return focusInputWindow(hwnd) }, func() error {
		if err := moveCursorToClient(hwnd, x, y); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		down := systemInput{Type: 0, Data: mouseInput{Flags: 0x0002}}
		if err := sendSystemInput(&down); err != nil {
			return err
		}
		up := systemInput{Type: 0, Data: mouseInput{Flags: 0x0004}}
		return sendSystemInput(&up)
	})
}

// sendForegroundDrag drags with the left button through SendInput: the
// cursor moves as absolute mouse input, which raises the raw-input motion
// and WM_MOUSEMOVE a game reads during a drag.
func sendForegroundDrag(ctx context.Context, hwnd uintptr, x1, y1, x2, y2, ms int) error {
	d := mouseDrag{
		focus: func() error { return focusInputWindow(hwnd) },
		move:  func(x, y int) error { return moveCursorAbsolute(hwnd, x, y) },
		button: func(down bool) error {
			in := systemInput{Type: 0, Data: mouseInput{Flags: mouseButtonFlag(1, !down)}}
			return sendSystemInput(&in)
		},
		wait: waitContext,
	}
	return d.drag(ctx, x1, y1, x2, y2, ms)
}

func waitContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// moveCursorAbsolute moves the cursor to a client pixel of hwnd with
// SendInput (MOUSEEVENTF_MOVE | ABSOLUTE | VIRTUALDESK), whose coordinates
// are normalized to 0–65535 across the virtual desktop.
func moveCursorAbsolute(hwnd uintptr, x, y int) error {
	pt := point{X: int32(x), Y: int32(y)}
	if ok, _, err := user.NewProc("ClientToScreen").Call(hwnd, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return fmt.Errorf("ClientToScreen: %w", err)
	}
	metric := user.NewProc("GetSystemMetrics")
	vx, _, _ := metric.Call(76) // SM_XVIRTUALSCREEN
	vy, _, _ := metric.Call(77)
	vw, _, _ := metric.Call(78) // SM_CXVIRTUALSCREEN
	vh, _, _ := metric.Call(79)
	if int32(vw) <= 0 || int32(vh) <= 0 {
		return fmt.Errorf("GetSystemMetrics reports no virtual screen")
	}
	nx := (int64(pt.X-int32(vx))*65536 + 32768) / int64(int32(vw))
	ny := (int64(pt.Y-int32(vy))*65536 + 32768) / int64(int32(vh))
	in := systemInput{Type: 0, Data: mouseInput{DX: int32(nx), DY: int32(ny), Flags: 0x0001 | 0x8000 | 0x4000}}
	return sendSystemInput(&in)
}

func inputWindowForeground(hwnd uintptr) bool {
	foreground, _, _ := user.NewProc("GetForegroundWindow").Call()
	return hwnd != 0 && foreground == hwnd
}

func focusInputWindow(hwnd uintptr) error {
	if hwnd == 0 {
		return fmt.Errorf("window is not connected")
	}
	if !inputWindowForeground(hwnd) {
		// The permission prompt can leave the console in the foreground. Join
		// its input queue briefly so the controller can activate its bound target.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		current := uintptr(windows.GetCurrentThreadId())
		foreground, _, _ := user.NewProc("GetForegroundWindow").Call()
		thread, _, _ := user.NewProc("GetWindowThreadProcessId").Call(foreground, 0)
		if thread != 0 && thread != current {
			if ok, _, _ := user.NewProc("AttachThreadInput").Call(current, thread, 1); ok != 0 {
				defer user.NewProc("AttachThreadInput").Call(current, thread, 0)
			}
		}
		user.NewProc("SetForegroundWindow").Call(hwnd)
		// Activation can be delivered asynchronously to another input queue.
		// Give the target a bounded opportunity to process it before checking.
		awaitForeground(hwnd)
		if !inputWindowForeground(hwnd) {
			// Windows refuses a foreground change to a process that did not
			// send the last input (the foreground lock): with one game in the
			// foreground, the attached-queue attempt above could not activate
			// the other one (2026-10-29 02:36, Genshin in front of ZZZ). A
			// synthetic ALT tap from this process makes it the last input
			// sender, after which SetForegroundWindow is honoured; games
			// ignore a lone ALT tap.
			if err := tapForegroundUnlockKey(); err != nil {
				return fmt.Errorf("focus the target window before keyboard or relative camera input: %w", err)
			}
			user.NewProc("SetForegroundWindow").Call(hwnd)
			awaitForeground(hwnd)
		}
		if !inputWindowForeground(hwnd) {
			return fmt.Errorf("focus the target window before keyboard or relative camera input")
		}
	}
	return nil
}

// awaitForeground waits briefly for hwnd to become the foreground window.
func awaitForeground(hwnd uintptr) {
	for deadline := time.Now().Add(300 * time.Millisecond); !inputWindowForeground(hwnd) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
}

// tapForegroundUnlockKey presses and releases ALT (VK_MENU, 0x12) through
// SendInput so this process counts as the last input sender and may change
// the foreground window.
func tapForegroundUnlockKey() error {
	key, err := keyboardScanCode(0x12)
	if err != nil {
		return err
	}
	if err := sendKeyboardInput(key); err != nil {
		return err
	}
	key.Flags |= keyUp
	return sendKeyboardInput(key)
}

func keyboardScanCode(vk int) (keyboardInput, error) {
	if isMouseButtonVK(vk) {
		return keyboardInput{VK: uint16(vk)}, nil
	}
	scan, _, _ := user.NewProc("MapVirtualKeyW").Call(uintptr(vk), mapVKToScanCode)
	if scan == 0 {
		return keyboardInput{}, fmt.Errorf("no Windows scan code for key %d", vk)
	}
	key := keyboardInput{Scan: uint16(scan & 0xff), Flags: keyScanCode}
	// Some keyboard layouts map the generic cursor VKs to keypad scan codes
	// without the E0 prefix. These names mean the dedicated cursor keys.
	if scan&0xff00 == 0xe000 || vk >= 37 && vk <= 40 {
		key.Flags |= keyExtended
	}
	return key, nil
}

type keyboardController struct {
	focus      func() error
	foreground func() bool
	scan       func(int) (keyboardInput, error)
	send       func(keyboardInput) error
}

func (k keyboardController) hold(ctx context.Context, name string, ms int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ms < 0 || ms > 360000 {
		return fmt.Errorf("invalid keyboard hold duration: %d", ms)
	}
	vk, err := KeyCode(name)
	if err != nil {
		return err
	}
	key, err := k.scan(vk)
	if err != nil {
		return err
	}
	if err = k.focus(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = k.send(key); err != nil {
		return err
	}
	wait := waitKeyboardHold(ctx, time.Duration(ms)*time.Millisecond, k.foreground)
	// Release the same scan code even after Stop or loss of focus. Refocusing or
	// skipping key-up here could leave a system-wide key pressed.
	key.Flags |= keyUp
	return errors.Join(wait, k.send(key))
}

func waitKeyboardHold(ctx context.Context, duration time.Duration, foreground func() bool) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !foreground() {
			return fmt.Errorf("target window lost focus; released the held key")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
		}
	}
}
