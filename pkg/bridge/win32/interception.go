package win32

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Interception's IOCTL_WRITE consumes Windows KEYBOARD_INPUT_DATA (12 bytes)
// and MOUSE_INPUT_DATA (24 bytes), rather than Win32 INPUT or HID reports.
// Protocol: https://github.com/oblitum/Interception/blob/master/library/interception.c
const (
	keyExtended = 0x0001
	keyUp       = 0x0002
	keyScanCode = 0x0008
	// keyE1 marks a key sent with the E1 prefix: Pause, the only one, is
	// E1 1D 45 on the wire (no Win32 KEYEVENTF_ value; this package's own).
	keyE1               = 0x0100
	mouseAbsolute       = 0x0001
	mouseVirtualDesktop = 0x0002
)

type keyboardInput struct {
	VK, Scan uint16
	Flags    uint32
}

type mouseInput struct {
	DX, DY       int32
	State, Flags uint16
	Rolling      int16
}

// packetDevice is an opened kernel device. A successful write acknowledges
// one complete input packet; closing it releases only our handle, not a key.
type packetDevice interface {
	write([]byte) error
	io.Closer
}

type interceptionInput struct {
	mu              sync.Mutex
	keyboard, mouse packetDevice
	keys            map[uint32]keyboardInput
	buttons         map[uint16]bool
	closed          bool
}

func isMouseButtonVK(vk int) bool { return vk == 1 || vk == 2 || vk == 4 }

func mouseButtonFlag(vk int, up bool) uint16 {
	var down uint16
	switch vk {
	case 1:
		down = 0x001
	case 2:
		down = 0x004
	case 4:
		down = 0x010
	}
	if up {
		return down << 1
	}
	return down
}

// keyboardPackets are the KEYBOARD_INPUT_DATA packets of one key stroke.
// Most keys are one packet. Pause is two, as the keyboard class driver
// reports it: make code 1D with KEY_E1, then 45 (Interception's
// INTERCEPTION_KEY_E1 is that same flag, 4).
func keyboardPackets(k keyboardInput) [][]byte {
	var flags uint16
	if k.Flags&keyUp != 0 {
		flags |= 1 // KEY_BREAK
	}
	if k.Flags&keyExtended != 0 {
		flags |= 2 // KEY_E0
	}
	if k.Flags&keyE1 != 0 {
		flags |= 4 // KEY_E1
	}
	packet := func(scan, flags uint16) []byte {
		b := make([]byte, 12)
		binary.LittleEndian.PutUint16(b[2:], scan)
		binary.LittleEndian.PutUint16(b[4:], flags)
		return b
	}
	out := [][]byte{packet(k.Scan, flags)}
	if k.Flags&keyE1 != 0 && k.Scan == 0x1D {
		out = append(out, packet(0x45, flags&1))
	}
	return out
}

// writeKey writes a stroke's packets in order; the first failure stops it.
func writeKey(device packetDevice, k keyboardInput) error {
	for _, p := range keyboardPackets(k) {
		if err := device.write(p); err != nil {
			return err
		}
	}
	return nil
}

func mousePacket(m mouseInput) []byte {
	b := make([]byte, 24)
	binary.LittleEndian.PutUint16(b[2:], m.Flags)
	binary.LittleEndian.PutUint16(b[4:], m.State)
	binary.LittleEndian.PutUint16(b[6:], uint16(m.Rolling))
	binary.LittleEndian.PutUint32(b[12:], uint32(m.DX))
	binary.LittleEndian.PutUint32(b[16:], uint32(m.DY))
	return b
}

func (i *interceptionInput) sendKey(k keyboardInput) error {
	if isMouseButtonVK(int(k.VK)) {
		return i.sendMouse(mouseInput{State: mouseButtonFlag(int(k.VK), k.Flags&keyUp != 0)})
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return fmt.Errorf("Interception input is closed")
	}
	if k.Scan == 0 || k.Scan > 0xff {
		return fmt.Errorf("invalid keyboard scan code: %d", k.Scan)
	}
	id := uint32(k.Scan) | (k.Flags&(keyExtended|keyE1))<<16
	if k.Flags&keyUp == 0 {
		if i.keys == nil {
			i.keys = map[uint32]keyboardInput{}
		}
		i.keys[id] = k
	}
	// A failed or short write may have reached the device. Remember down
	// before sending; only an acknowledged up clears the pending release.
	if err := writeKey(i.keyboard, k); err != nil {
		return err
	}
	if k.Flags&keyUp != 0 {
		delete(i.keys, id)
	}
	return nil
}

func (i *interceptionInput) sendMouse(m mouseInput) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return fmt.Errorf("Interception input is closed")
	}
	if i.buttons == nil {
		i.buttons = map[uint16]bool{}
	}
	for _, down := range []uint16{1, 4, 16} {
		if m.State&down != 0 {
			i.buttons[down] = true
		}
	}
	if err := i.mouse.write(mousePacket(m)); err != nil {
		return err
	}
	for _, down := range []uint16{1, 4, 16} {
		if m.State&(down<<1) != 0 {
			delete(i.buttons, down)
		}
	}
	return nil
}

// Release through the same devices even after cancellation or focus loss.
// Retain failed releases and handles so Close can be retried.
func (i *interceptionInput) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	var failures []error
	failures = append(failures, i.releaseKeysLocked())
	for down := range i.buttons {
		if err := i.mouse.write(mousePacket(mouseInput{State: down << 1})); err != nil {
			failures = append(failures, err)
		} else {
			delete(i.buttons, down)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	i.closed = true
	return errors.Join(i.keyboard.Close(), i.mouse.Close())
}

// releaseKeys keeps the connection usable after a canceled text operation.
func (i *interceptionInput) releaseKeys() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.releaseKeysLocked()
}

func (i *interceptionInput) releaseKeysLocked() error {
	var failures []error
	for id, k := range i.keys {
		k.Flags |= keyUp
		if err := writeKey(i.keyboard, k); err != nil {
			failures = append(failures, err)
		} else {
			delete(i.keys, id)
		}
	}
	return errors.Join(failures...)
}
