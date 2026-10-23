//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"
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

func sendKeyboardInput(key keyboardInput) error {
	in := keyboardEvent(key)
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
		user.NewProc("SetForegroundWindow").Call(hwnd)
		if !inputWindowForeground(hwnd) {
			return fmt.Errorf("focus the target window before keyboard or relative camera input")
		}
	}
	return nil
}

func keyboardScanCode(vk int) (keyboardInput, error) {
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
