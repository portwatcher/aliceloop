package win32

import (
	"bytes"
	"errors"
	"testing"
)

type recordingDevice struct {
	packets [][]byte
	fail    error
	closed  bool
}

func (d *recordingDevice) write(b []byte) error {
	if d.closed {
		return errors.New("write after device close")
	}
	d.packets = append(d.packets, append([]byte(nil), b...))
	return d.fail
}

func (d *recordingDevice) Close() error { d.closed = true; return nil }

// Literal packets follow the kernel KEYBOARD_INPUT_DATA/MOUSE_INPUT_DATA
// layout documented by Interception, independent of Go struct alignment.
func TestInterceptionWritesKernelInputPackets(t *testing.T) {
	kb, mouse := &recordingDevice{}, &recordingDevice{}
	i := &interceptionInput{keyboard: kb, mouse: mouse}
	key := keyboardInput{Scan: 0x48, Flags: keyScanCode | keyExtended}
	if err := i.sendKey(key); err != nil {
		t.Fatal(err)
	}
	key.Flags |= keyUp
	if err := i.sendKey(key); err != nil {
		t.Fatal(err)
	}
	wantKeys := [][]byte{
		{0, 0, 0x48, 0, 2, 0, 0, 0, 0, 0, 0, 0},
		{0, 0, 0x48, 0, 3, 0, 0, 0, 0, 0, 0, 0},
	}
	for n, want := range wantKeys {
		if !bytes.Equal(kb.packets[n], want) {
			t.Fatalf("keyboard %d: %x, want %x", n, kb.packets[n], want)
		}
	}
	for _, tc := range []struct {
		event mouseInput
		want  []byte
	}{
		{mouseInput{DX: -5, DY: 7}, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xfb, 0xff, 0xff, 0xff, 7, 0, 0, 0, 0, 0, 0, 0}},
		{mouseInput{DX: 32768, DY: 65535, Flags: mouseAbsolute | mouseVirtualDesktop}, []byte{0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0, 0, 0xff, 0xff, 0, 0, 0, 0, 0, 0}},
		{mouseInput{State: 0x400, Rolling: -120}, []byte{0, 0, 0, 0, 0, 4, 0x88, 0xff, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}},
	} {
		if err := i.sendMouse(tc.event); err != nil {
			t.Fatal(err)
		}
		if got := mouse.packets[len(mouse.packets)-1]; !bytes.Equal(got, tc.want) {
			t.Fatalf("mouse: %x, want %x", got, tc.want)
		}
	}
	for _, tc := range []struct {
		vk       uint16
		down, up byte
	}{{1, 1, 2}, {2, 4, 8}, {4, 16, 32}} {
		for _, up := range []bool{false, true} {
			flags, want := uint32(0), tc.down
			if up {
				flags, want = keyUp, tc.up
			}
			if err := i.sendKey(keyboardInput{VK: tc.vk, Flags: flags}); err != nil {
				t.Fatal(err)
			}
			packet := make([]byte, 24)
			packet[4] = want
			if got := mouse.packets[len(mouse.packets)-1]; !bytes.Equal(got, packet) {
				t.Fatalf("button %d: %x, want %x", tc.vk, got, packet)
			}
		}
	}
	if err := i.Close(); err != nil {
		t.Fatal(err)
	}
	if len(kb.packets) != 2 || len(mouse.packets) != 9 {
		t.Fatal("released inputs were sent again at close")
	}
}

func TestInterceptionRetainsUncertainPressesUntilReleaseAcknowledged(t *testing.T) {
	for _, failedDown := range []bool{false, true} {
		t.Run(map[bool]string{false: "release fails", true: "press fails"}[failedDown], func(t *testing.T) {
			failure := errors.New("device rejected packet")
			kb, mouse := &recordingDevice{}, &recordingDevice{}
			i := &interceptionInput{keyboard: kb, mouse: mouse}
			if failedDown {
				kb.fail, mouse.fail = failure, failure
			}
			keyErr := i.sendKey(keyboardInput{Scan: 0x11, Flags: keyScanCode})
			buttonErr := i.sendKey(keyboardInput{VK: 1})
			if errors.Is(keyErr, failure) != failedDown || errors.Is(buttonErr, failure) != failedDown {
				t.Fatal("press errors were lost")
			}
			kb.fail, mouse.fail = failure, failure
			if err := i.Close(); !errors.Is(err, failure) {
				t.Fatalf("close: %v", err)
			}
			if kb.closed || mouse.closed {
				t.Fatal("devices closed before release acknowledged")
			}
			kb.fail, mouse.fail = nil, nil
			if err := i.Close(); err != nil {
				t.Fatal(err)
			}
			if !kb.closed || !mouse.closed {
				t.Fatal("devices leaked after release")
			}
			if got := kb.packets[len(kb.packets)-1]; !bytes.Equal(got, []byte{0, 0, 0x11, 0, 1, 0, 0, 0, 0, 0, 0, 0}) {
				t.Fatalf("release: %x", got)
			}
			if got := mouse.packets[len(mouse.packets)-1]; len(got) != 24 || got[4] != 2 {
				t.Fatalf("button release: %x", got)
			}
			if err := i.sendKey(keyboardInput{Scan: 0x11}); err == nil {
				t.Fatal("input accepted after close")
			}
			if err := i.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
