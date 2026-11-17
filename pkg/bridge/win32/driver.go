package win32

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"

	"github.com/portwatcher/aliceloop/pkg/stopkey"
)

type Driver struct {
	Title string
	// Window, when set, is the window to connect to (one ListWindows
	// found); otherwise Connect searches by Title.
	Window           uintptr
	OCR              bridge.OCRRecognizer
	PermissionNotice func(string)
	// StopKey is the run's stop key (pkg/stopkey). An elevated game in the
	// foreground keeps it from every unelevated process, so through the
	// elevated helper the helper watches it: input stops there at once,
	// and OnStopKey is called once.
	StopKey    stopkey.Key
	OnStopKey  func()
	stopSignal <-chan struct{}
	input      *interceptionInput
	inputErr   error
	hwnd       uintptr
	remote     bridge.TargetDriver
	mu         sync.Mutex
	held       map[string]int
	// remoteCapture: a raw capture in this process failed or came back
	// black beside the elevated helper, so raw captures go through it.
	remoteCapture bool
}

// Elevated reports whether capture and input use the permission-scoped helper.
func (d *Driver) Elevated() bool { return d.remote != nil }

// black says a frame is black at a grid of points across it: a window this
// process may not read back renders nothing.
func black(img *image.RGBA) bool {
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return true
	}
	for gy := 1; gy < 8; gy++ {
		for gx := 1; gx < 8; gx++ {
			c := img.RGBAAt(b.Min.X+b.Dx()*gx/8, b.Min.Y+b.Dy()*gy/8)
			if c.R|c.G|c.B != 0 {
				return false
			}
		}
	}
	return true
}

// CapturesLocally says raw captures do not cross the elevated helper's pipe:
// this process reads the window itself (as a viewer does) and only input
// goes through the helper, so a capture does not hold input back.
func (d *Driver) CapturesLocally() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.remote == nil || !d.remoteCapture
}

func (d *Driver) Name() string {
	if d.remote != nil {
		return "win32 (Interception; Windows permission approved)"
	}
	return "win32 (Interception)"
}
func (d *Driver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if d.OCR == nil {
		return (bridge.NoOCR{}).RecognizeROI(ctx, img, r, kind)
	}
	return d.OCR.RecognizeROI(ctx, img, r, kind)
}
func KeyCode(key string) (int, error) {
	k := strings.ToUpper(key)
	if len(k) == 1 && ((k[0] >= 'A' && k[0] <= 'Z') || (k[0] >= '0' && k[0] <= '9')) {
		return int(k[0]), nil
	}
	keys := map[string]int{"LMB": 1, "MOUSE_LEFT": 1, "RMB": 2, "MOUSE_RIGHT": 2, "MMB": 4, "MOUSE_MIDDLE": 4, "SPACE": 32, "ENTER": 13, "ESC": 27, "TAB": 9, "SHIFT": 16, "CTRL": 17, "ALT": 18, "UP": 38, "DOWN": 40, "LEFT": 37, "RIGHT": 39, "BACKSPACE": 8, "F1": 112, "F2": 113, "F3": 114, "F4": 115, "F5": 116, "F6": 117, "F7": 118, "F8": 119, "F9": 120, "F10": 121, "F11": 122, "F12": 123, "PAUSE": 19}
	if n, ok := keys[k]; ok {
		return n, nil
	}
	return 0, fmt.Errorf("unsupported Windows key %q", key)
}

// stopKeySignal is closed when the stop key is pressed (the elevated
// helper's driver only).
func (d *Driver) stopKeySignal() <-chan struct{} { return d.stopSignal }
