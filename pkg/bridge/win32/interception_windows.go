//go:build windows

package win32

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	interceptionWrite      = 0x222080
	interceptionHardwareID = 0x222200
)

type interceptionDevice struct{ handle windows.Handle }

func (d *interceptionDevice) write(packet []byte) error {
	var written uint32
	err := windows.DeviceIoControl(d.handle, interceptionWrite, &packet[0], uint32(len(packet)), nil, 0, &written, nil)
	runtime.KeepAlive(packet)
	if err != nil {
		return fmt.Errorf("Interception input: %w", err)
	}
	if written != uint32(len(packet)) {
		return fmt.Errorf("Interception accepted %d of %d input bytes", written, len(packet))
	}
	return nil
}

func (d *interceptionDevice) Close() error { return windows.CloseHandle(d.handle) }

// Probe hardware IDs without capturing physical input or sending test events.
// Devices 00–09 are keyboards, 10–19 mice. Only retain the selected handles.
func openInterceptionDevice(first, last int) (packetDevice, error) {
	var lastErr error
	for index := first; index <= last; index++ {
		path, _ := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\interception%02d`, index))
		h, err := windows.CreateFile(path, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			lastErr = err
			continue
		}
		var id [512]uint16
		var size uint32
		err = windows.DeviceIoControl(h, interceptionHardwareID, nil, 0, (*byte)(unsafe.Pointer(&id[0])), uint32(unsafe.Sizeof(id)), &size, nil)
		if err == nil && size >= 2 && id[0] != 0 {
			return &interceptionDevice{handle: h}, nil
		}
		windows.CloseHandle(h)
		if err != nil {
			lastErr = err
		}
	}
	return nil, fmt.Errorf("no Interception device in slots %02d–%02d (install the Interception driver, restart Windows and connect a keyboard and mouse; see docs/windows-input.md): %v", first, last, lastErr)
}

func openInterception() (*interceptionInput, error) {
	keyboard, err := openInterceptionDevice(0, 9)
	if err != nil {
		return nil, err
	}
	mouse, err := openInterceptionDevice(10, 19)
	if err != nil {
		keyboard.Close()
		return nil, err
	}
	return &interceptionInput{keyboard: keyboard, mouse: mouse}, nil
}

// CheckInput checks the installed driver and both devices without injecting input.
func CheckInput() error {
	input, err := openInterception()
	if err != nil {
		return err
	}
	return input.Close()
}
