//go:build windows

package win32

import (
	"testing"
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
