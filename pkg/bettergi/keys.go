package bettergi

import (
	"strconv"
	"strings"
)

// virtualKeys are the Win32 virtual-key codes the importer translates,
// named as in User32.VK without the VK_ prefix.
var virtualKeys = map[string]int{
	"LBUTTON": 0x01, "RBUTTON": 0x02, "MBUTTON": 0x04, "XBUTTON1": 0x05, "XBUTTON2": 0x06,
	"BACK": 0x08, "TAB": 0x09, "RETURN": 0x0D, "SHIFT": 0x10, "CONTROL": 0x11, "MENU": 0x12,
	"ESCAPE": 0x1B, "SPACE": 0x20, "LEFT": 0x25, "UP": 0x26, "RIGHT": 0x27, "DOWN": 0x28,
	"LSHIFT": 0xA0, "RSHIFT": 0xA1, "LCONTROL": 0xA2, "RCONTROL": 0xA3, "LMENU": 0xA4, "RMENU": 0xA5,
	"OEM_3": 0xC0,
}

func init() {
	for c := 'A'; c <= 'Z'; c++ {
		virtualKeys[string(c)] = int(c)
	}
	for c := '0'; c <= '9'; c++ {
		virtualKeys[string(c)] = int(c)
	}
	for i := 1; i <= 12; i++ {
		virtualKeys["F"+strconv.Itoa(i)] = 0x6F + i
	}
}

// VirtualKey resolves a BetterGI key argument ("VK_E", "e", "VK_LCONTROL")
// to its canonical name and Win32 virtual-key code.
func VirtualKey(arg string) (string, int, bool) {
	name := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(arg)), "VK_")
	vk, ok := virtualKeys[name]
	return name, vk, ok
}
