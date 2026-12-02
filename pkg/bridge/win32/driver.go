package win32

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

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
	// remoteCapture: a raw capture in this process failed or did not match
	// the elevated helper's, so raw captures go through the helper;
	// verifiedAt is when a local one last matched.
	remoteCapture bool
	verifiedAt    time.Time
	// glide spreads this process's own glides (the helper's side); move
	// sends the run's moves to the helper as glides (glide.go)
	glide *glider
	move  *mover
}

// mouseGlider moves the mouse by dx, dy spread over ms milliseconds,
// returning at once.
type mouseGlider interface {
	MouseGlide(ctx context.Context, dx, dy, ms int) error
}

// stopGlide drops the glide left and refuses later ones (the helper's stop
// key, its session's end).
func (d *Driver) stopGlide() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.glide != nil {
		d.glide.stop()
		d.glide = nil
	}
	if d.move != nil {
		d.move.close()
		d.move = nil
	}
}

// Elevated reports whether capture and input use the permission-scoped helper.
func (d *Driver) Elevated() bool { return d.remote != nil }

// sameFrame says two captures taken a moment apart show the same picture:
// the same size, and a grid of 32x18 points across them differing by at
// most 24 per channel on average (the game moved a little between them).
// A capture of an elevated window that this process cannot read back is a
// frozen or empty picture, far from the helper's.
func sameFrame(a, b *image.RGBA) bool {
	ra, rb := a.Bounds(), b.Bounds()
	if ra.Dx() != rb.Dx() || ra.Dy() != rb.Dy() || ra.Dx() == 0 || ra.Dy() == 0 {
		return false
	}
	var diff, n int
	for gy := range 18 {
		for gx := range 32 {
			x, y := ra.Dx()*(2*gx+1)/64, ra.Dy()*(2*gy+1)/36
			ca, cb := a.RGBAAt(ra.Min.X+x, ra.Min.Y+y), b.RGBAAt(rb.Min.X+x, rb.Min.Y+y)
			diff += absDiff(ca.R, cb.R) + absDiff(ca.G, cb.G) + absDiff(ca.B, cb.B)
			n += 3
		}
	}
	return diff <= 24*n
}

// useRemote sends this and every later raw capture through the helper.
func (d *Driver) useRemote() {
	d.mu.Lock()
	d.remoteCapture = true
	d.mu.Unlock()
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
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
