//go:build windows

package win32

import (
	"context"
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const mapVKToScanCode = 4

type point struct{ X, Y int32 }

func (d *Driver) sendKeyboardInput(k keyboardInput) error {
	if d.input == nil {
		return fmt.Errorf("Interception input is not connected")
	}
	return d.input.sendKey(k)
}

func (d *Driver) sendMouseInput(m mouseInput) error {
	if d.input == nil {
		return fmt.Errorf("Interception input is not connected")
	}
	return d.input.sendMouse(m)
}

func (d *Driver) focusInputWindow() error { return focusInputWindow(d.hwnd) }

// Convert client pixels to Interception absolute coordinates on the virtual desktop.
func (d *Driver) moveCursorAbsolute(x, y int) error {
	pt := point{X: int32(x), Y: int32(y)}
	if ok, _, err := user.NewProc("ClientToScreen").Call(d.hwnd, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return fmt.Errorf("ClientToScreen: %w", err)
	}
	metric := user.NewProc("GetSystemMetrics")
	vx, _, _ := metric.Call(76)
	vy, _, _ := metric.Call(77)
	vw, _, _ := metric.Call(78)
	vh, _, _ := metric.Call(79)
	if int32(vw) <= 0 || int32(vh) <= 0 {
		return fmt.Errorf("GetSystemMetrics reports no virtual screen")
	}
	nx := (int64(pt.X)-int64(int32(vx)))*65536 + 32768
	ny := (int64(pt.Y)-int64(int32(vy)))*65536 + 32768
	nx /= int64(int32(vw))
	ny /= int64(int32(vh))
	if nx < 0 || nx > 65535 || ny < 0 || ny > 65535 {
		return fmt.Errorf("target pixel is outside the virtual desktop")
	}
	return d.sendMouseInput(mouseInput{DX: int32(nx), DY: int32(ny), Flags: mouseAbsolute | mouseVirtualDesktop})
}

func (d *Driver) foregroundClick(ctx context.Context, x, y int) (err error) {
	if err := focusedInput(ctx, d.focusInputWindow, func() error { return d.moveCursorAbsolute(x, y) }); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.sendKeyboardInput(keyboardInput{VK: 1}); err != nil {
		return err
	}
	return d.sendKeyboardInput(keyboardInput{VK: 1, Flags: keyUp})
}

func (d *Driver) foregroundDrag(ctx context.Context, x1, y1, x2, y2, ms int) error {
	drag := mouseDrag{
		focus: d.focusInputWindow,
		move: func(x, y int) error {
			if !inputWindowForeground(d.hwnd) {
				return fmt.Errorf("target window lost focus; released the held button")
			}
			return d.moveCursorAbsolute(x, y)
		},
		button: func(down bool) error { return d.sendMouseInput(mouseInput{State: mouseButtonFlag(1, !down)}) },
		wait: func(ctx context.Context, duration time.Duration) error {
			return waitKeyboardHold(ctx, duration, func() bool { return inputWindowForeground(d.hwnd) })
		},
	}
	return drag.drag(ctx, x1, y1, x2, y2, ms)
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
			// ignore a lone ALT tap. The tap goes through SendInput, not the
			// input driver: an ALT written by Interception arrives as device
			// input and did not lift the lock (2026-11-06 01:49, ZZZ behind
			// this app's window a minute after the owner's UAC click).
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

// win32Input is the Win32 INPUT record of a keyboard event for SendInput. The
// INPUT union is as large as MOUSEINPUT, 8 bytes more than KEYBDINPUT, and
// SendInput rejects a record whose size differs.
type win32Input struct {
	Type uint32
	Key  win32KeyboardInput
	_    [8]byte
}

type win32KeyboardInput struct {
	VK, Scan    uint16
	Flags, Time uint32
	ExtraInfo   uintptr
}

const (
	inputKeyboard   = 1
	keyEventKeyUp   = 0x0002
	foregroundAltVK = 0x12
)

// tapForegroundUnlockKey presses and releases ALT (VK_MENU) through SendInput
// so this process counts as the last input sender and may change the
// foreground window. The tap reaches the window still in front, not the target.
func tapForegroundUnlockKey() error {
	for _, flags := range []uint32{0, keyEventKeyUp} {
		in := win32Input{Type: inputKeyboard, Key: win32KeyboardInput{VK: foregroundAltVK, Flags: flags}}
		if n, _, err := user.NewProc("SendInput").Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); n != 1 {
			return fmt.Errorf("SendInput refused the ALT tap: %w", err)
		}
	}
	return nil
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
