package win32

// WindowInfo is a visible top-level window: its handle, title, owning
// process (Process is the executable's file name, empty when Windows does
// not say) and client area, zero while minimized.
type WindowInfo struct {
	Handle    uintptr
	Title     string
	PID       uint32
	Process   string
	Width     int
	Height    int
	Minimized bool
}
