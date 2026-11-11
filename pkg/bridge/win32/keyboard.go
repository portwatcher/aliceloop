package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
)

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

// scanFromMapped is the Interception stroke of a virtual key from what
// MapVirtualKey(vk, MAPVK_VK_TO_VSC_EX) returned: the scan code in the low
// byte and its prefix in the high one (E0 extended, E1 for Pause, whose
// 0xE11D was once sent as a bare 1D, Left Ctrl).
func scanFromMapped(vk int, mapped uint32) (keyboardInput, error) {
	if vk == 0x13 { // Pause: E1 1D 45 on every layout
		return keyboardInput{Scan: 0x1D, Flags: keyScanCode | keyE1}, nil
	}
	if mapped&0xff == 0 {
		return keyboardInput{}, fmt.Errorf("no Windows scan code for key %d", vk)
	}
	key := keyboardInput{Scan: uint16(mapped & 0xff), Flags: keyScanCode}
	switch mapped & 0xff00 {
	case 0xe000:
		key.Flags |= keyExtended
	case 0xe100:
		key.Flags |= keyE1
	}
	// Some keyboard layouts map the generic cursor VKs to keypad scan codes
	// without the E0 prefix. These names mean the dedicated cursor keys.
	if vk >= 37 && vk <= 40 {
		key.Flags |= keyExtended
	}
	return key, nil
}
