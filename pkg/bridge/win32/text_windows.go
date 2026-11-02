//go:build windows

package win32

import (
	"context"
	"fmt"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// InputText types CAPTCHA text through the same Interception device as keys.
// It does not modify the clipboard or switch the target's keyboard layout.
func (d *Driver) InputText(ctx context.Context, text string) error {
	if err := validateText(text); err != nil {
		return err
	}
	if d.remote != nil {
		return d.remote.(bridge.TextInput).InputText(ctx, text)
	}
	k := keyboardController{focus: d.focusInputWindow, foreground: func() bool { return inputWindowForeground(d.hwnd) }, send: d.sendKeyboardInput}
	return k.typeText(ctx, text, d.prepareText)
}

func (d *Driver) prepareText(text string) ([]textStroke, error) {
	thread, _, _ := user.NewProc("GetWindowThreadProcessId").Call(d.hwnd, 0)
	if thread == 0 {
		return nil, fmt.Errorf("text input target has no input thread")
	}
	// Do not attach input queues to read state: AttachThreadInput resets
	// keyboard state. The target layout can be queried by thread ID directly.
	for _, vk := range []uintptr{16, 17, 18, 91, 92} {
		state, _, _ := user.NewProc("GetAsyncKeyState").Call(vk)
		if state&0x8000 != 0 {
			return nil, fmt.Errorf("release modifier keys before text input")
		}
	}
	layout, _, _ := user.NewProc("GetKeyboardLayout").Call(thread)
	caps, _, _ := user.NewProc("GetKeyState").Call(20)
	var strokes []textStroke
	for _, r := range text {
		translated, _, _ := user.NewProc("VkKeyScanExW").Call(uintptr(r), layout)
		if uint16(translated) == 0xffff || translated>>8&0xff > 1 {
			return nil, fmt.Errorf("character %U needs an unsupported keyboard layout or modifier", r)
		}
		shift := translated&0x100 != 0
		if caps&1 != 0 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			shift = !shift
		}
		var stroke textStroke
		if shift {
			key, err := textScan(16, layout)
			if err != nil {
				return nil, err
			}
			stroke = append(stroke, key)
		}
		key, err := textScan(translated&0xff, layout)
		if err != nil {
			return nil, err
		}
		strokes = append(strokes, append(stroke, key))
	}
	return strokes, nil
}

func textScan(vk, layout uintptr) (keyboardInput, error) {
	scan, _, _ := user.NewProc("MapVirtualKeyExW").Call(vk, mapVKToScanCode, layout)
	if scan == 0 {
		return keyboardInput{}, fmt.Errorf("no text scan code for key %d", vk)
	}
	key := keyboardInput{VK: uint16(vk), Scan: uint16(scan & 0xff), Flags: keyScanCode}
	if scan&0xff00 == 0xe000 {
		key.Flags |= keyExtended
	}
	return key, nil
}

// Release exact scan codes recorded by Interception, including keys whose
// acknowledgement failed. Do not guess a scan code from another thread's layout.
func (d *Driver) releaseControllerText(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.input == nil {
		return fmt.Errorf("Interception input is not connected")
	}
	return d.input.releaseKeys()
}
