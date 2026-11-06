//go:build windows

package win32

import (
	"os"
	"testing"
	"unsafe"
)

func TestKeyboardScanCodes(t *testing.T) {
	for _, name := range []string{"W", "A", "S", "D", "SPACE", "SHIFT", "CTRL", "ALT", "ENTER", "F1", "UP", "DOWN", "LEFT", "RIGHT"} {
		t.Run(name, func(t *testing.T) {
			vk, err := KeyCode(name)
			if err != nil {
				t.Fatal(err)
			}
			key, err := keyboardScanCode(vk)
			if err != nil || key.VK != 0 || key.Scan == 0 || key.Flags&keyScanCode == 0 {
				t.Fatalf("scan-code input: %+v, error=%v", key, err)
			}
			extended := name == "UP" || name == "DOWN" || name == "LEFT" || name == "RIGHT"
			if (key.Flags&keyExtended != 0) != extended {
				t.Fatalf("extended key flag: %+v", key)
			}
		})
	}
	if _, err := keyboardScanCode(0); err == nil {
		t.Fatal("unmapped key accepted")
	}
	for _, btn := range []string{"LMB", "RMB", "MMB"} {
		vk, err := KeyCode(btn)
		if err != nil {
			t.Fatal(err)
		}
		in, err := keyboardScanCode(vk)
		if err != nil || in.VK != uint16(vk) || !isMouseButtonVK(int(in.VK)) {
			t.Fatalf("mouse button %s mapping failed: %+v %v", btn, in, err)
		}
		if mouseButtonFlag(vk, false) == 0 || mouseButtonFlag(vk, true) == 0 || mouseButtonFlag(vk, false) == mouseButtonFlag(vk, true) {
			t.Fatalf("invalid mouse button flags for %s", btn)
		}
	}
}

// SendInput rejects an INPUT record of the wrong size, and the foreground
// unlock then fails on every run.
func TestWin32InputRecordSize(t *testing.T) {
	want := uintptr(28)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		want = 40
	}
	if got := unsafe.Sizeof(win32Input{}); got != want {
		t.Fatalf("INPUT record is %d bytes, Windows expects %d", got, want)
	}
}

// TestFocusInputWindowLive activates a real window held back by the
// foreground lock. It sends an ALT tap to the desktop, so it runs only when
// ALICELOOP_LIVE_FOCUS_TITLE names a visible window that is not in front and
// another process sent input within the last 200 s.
func TestFocusInputWindowLive(t *testing.T) {
	title := os.Getenv("ALICELOOP_LIVE_FOCUS_TITLE")
	if title == "" {
		t.Skip("set ALICELOOP_LIVE_FOCUS_TITLE to a window behind the foreground lock")
	}
	hwnd, err := FindWindow(title)
	if err != nil {
		t.Fatal(err)
	}
	if inputWindowForeground(hwnd) {
		t.Skip("target is already in front; inconclusive")
	}
	user.NewProc("SetForegroundWindow").Call(hwnd)
	awaitForeground(hwnd)
	if inputWindowForeground(hwnd) {
		// Still prove that SendInput accepts the record before giving up.
		if err := tapForegroundUnlockKey(); err != nil {
			t.Fatal(err)
		}
		t.Skip("plain SetForegroundWindow succeeded: the foreground lock was not active; inconclusive")
	}
	if err := focusInputWindow(hwnd); err != nil {
		t.Fatal(err)
	}
}
