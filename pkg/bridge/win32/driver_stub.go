//go:build !windows

package win32

import (
	"context"
	"fmt"
	"image"
)

func unavailable() error {
	return fmt.Errorf("win32 driver requires Windows; use adb or sim on this host")
}
func CheckInput() error                                 { return unavailable() }
func FindWindow(string) (uintptr, error)                { return 0, unavailable() }
func RunElevatedHelper(context.Context, []string) error { return unavailable() }
func (d *Driver) Connect(context.Context) error         { return unavailable() }
func (d *Driver) Screencap(context.Context) (image.Image, []byte, error) {
	return nil, nil, unavailable()
}
func (d *Driver) CaptureRaw(context.Context) (*image.RGBA, error)      { return nil, unavailable() }
func (d *Driver) StopApp(context.Context) error                        { return unavailable() }
func (d *Driver) Tap(context.Context, int, int) error                  { return unavailable() }
func (d *Driver) Swipe(context.Context, int, int, int, int, int) error { return unavailable() }
func (d *Driver) KeyTap(context.Context, string) error                 { return unavailable() }
func (d *Driver) KeyHold(context.Context, string, int) error           { return unavailable() }
func (d *Driver) KeyDown(context.Context, string) error                { return unavailable() }
func (d *Driver) KeyUp(context.Context, string) error                  { return unavailable() }
func (d *Driver) InputText(context.Context, string) error              { return unavailable() }
func (d *Driver) MouseMoveRel(context.Context, int, int) error         { return unavailable() }
func (d *Driver) MouseGlide(context.Context, int, int, int) error      { return unavailable() }
func (d *Driver) MoveSmooth(context.Context, int, int) error           { return unavailable() }
func (d *Driver) SmoothMoves() bool                                    { return false }
func (d *Driver) Wheel(context.Context, *image.Point, int) error       { return unavailable() }
func (d *Driver) Close() error                                         { return nil }

// Viewer captures a window (Windows only).
type Viewer struct{}

func NewViewer(string) (*Viewer, error)                         { return nil, unavailable() }
func (*Viewer) CaptureRaw(context.Context) (*image.RGBA, error) { return nil, unavailable() }
func (*Viewer) CaptureRawInto(context.Context, *image.RGBA) (*image.RGBA, error) {
	return nil, unavailable()
}
func (*Viewer) Foreground() bool          { return false }
func (*Viewer) Exists() bool              { return false }
func NeedsElevation(string) (bool, error) { return false, unavailable() }

// Beep sounds nothing off Windows.
func Beep(int, int) {}
