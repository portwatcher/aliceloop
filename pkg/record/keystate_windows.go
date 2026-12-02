//go:build windows

package record

var procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

// mouseVKs name the mouse buttons' virtual keys as raw input does.
var mouseVKs = map[uint16]string{0x01: "LMB", 0x02: "RMB", 0x04: "MMB", 0x05: "X1", 0x06: "X2"}

// keysDown reads which keys and mouse buttons are down now
// (GetAsyncKeyState, the physical state): the keys a recording starts or
// regains the foreground with. Shift, Ctrl and Alt are read by side, as
// raw input tells them apart; their generic codes and VK_CANCEL (Ctrl's
// Break) are skipped.
func keysDown() []Input {
	var out []Input
	for vk := uint16(1); vk < 0xFF; vk++ {
		switch vk {
		case 0x03, 0x10, 0x11, 0x12:
			continue
		}
		r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
		if r&0x8000 == 0 {
			continue
		}
		if name, ok := mouseVKs[vk]; ok {
			out = append(out, Input{Key: name})
			continue
		}
		out = append(out, Input{Key: KeyName(vk), Code: physicalKey(vk, 0, false)})
	}
	return out
}
