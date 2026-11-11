//go:build windows

package win32

import (
	"context"
	"image"

	"golang.org/x/sys/windows"
)

// Viewer captures a window and sends it nothing (a recording of the
// player's own play): no input device opened, no elevated helper, and no
// restore of a minimized window (a full-screen game minimizes itself when
// the player alt-tabs away; restoring it would fight the player). Run
// from a process at the window's integrity level (NeedsElevation).
type Viewer struct{ d Driver }

// NewViewer finds the window titled title.
func NewViewer(title string) (*Viewer, error) {
	h, err := FindWindow(title)
	if err != nil {
		return nil, err
	}
	return &Viewer{d: Driver{hwnd: h}}, nil
}

// CaptureRaw captures the window's client area; a minimized window is an
// error, not restored.
func (v *Viewer) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	return v.d.captureClient(ctx, nil, false)
}

// CaptureRawInto is CaptureRaw into dst's pixels when dst has the
// client's size: a recording reuses its frame buffers.
func (v *Viewer) CaptureRawInto(ctx context.Context, dst *image.RGBA) (*image.RGBA, error) {
	return v.d.captureClient(ctx, dst, false)
}

// Exists says whether the window still exists (IsWindow).
func (v *Viewer) Exists() bool {
	ok, _, _ := user.NewProc("IsWindow").Call(v.d.hwnd)
	return ok != 0
}

// Foreground says whether the window has the foreground.
func (v *Viewer) Foreground() bool { return v.d.Foreground() }

// NeedsElevation says whether the window titled title belongs to a process
// at a higher integrity level than this one (an elevated game seen from an
// unelevated process), which hides its input from this one.
func NeedsElevation(title string) (bool, error) {
	h, err := FindWindow(title)
	if err != nil {
		return false, err
	}
	return needsElevation(h)
}

var procBeep = windows.NewLazySystemDLL("kernel32.dll").NewProc("Beep")

// Beep sounds a tone of freq hertz for ms milliseconds and returns after
// it: a cue for a player whose screen is the game's (a recording started).
func Beep(freq, ms int) { procBeep.Call(uintptr(freq), uintptr(ms)) }
