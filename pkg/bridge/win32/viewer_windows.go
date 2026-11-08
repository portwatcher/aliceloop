//go:build windows

package win32

import (
	"context"
	"image"
)

// Viewer captures a window and sends it nothing (a recording of the
// player's own play): no input device opened, no elevated helper. Run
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

// CaptureRaw captures the window's client area.
func (v *Viewer) CaptureRaw(ctx context.Context) (*image.RGBA, error) { return v.d.captureRaw(ctx) }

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
