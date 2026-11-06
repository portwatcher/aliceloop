//go:build windows

package win32

// Foreground reports whether the connected window is the foreground one,
// where keyboard and camera input lands. A loop that runs on its own can
// pause instead of sending input elsewhere.
func (d *Driver) Foreground() bool { return inputWindowForeground(d.hwnd) }

// KeyPressed reports whether key is held on the physical keyboard now
// (GetAsyncKeyState), for a stop key the person can press at any time.
func KeyPressed(key string) bool {
	code, err := KeyCode(key)
	if err != nil {
		return false
	}
	state, _, _ := user.NewProc("GetAsyncKeyState").Call(uintptr(code))
	return state&0x8000 != 0
}
