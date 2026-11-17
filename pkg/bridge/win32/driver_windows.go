//go:build windows

package win32

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

var user = syscall.NewLazyDLL("user32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")

type rect struct{ Left, Top, Right, Bottom int32 }

func FindWindow(title string) (uintptr, error) {
	if strings.TrimSpace(title) == "" {
		return 0, fmt.Errorf("window_title is required")
	}
	p, e := syscall.UTF16PtrFromString(title)
	if e != nil {
		return 0, e
	}
	h, _, _ := user.NewProc("FindWindowW").Call(0, uintptr(unsafe.Pointer(p)))
	if h != 0 {
		return h, nil
	}
	needle := strings.ToLower(title)
	var found uintptr
	enumWindows(func(hwnd uintptr) bool {
		visible, _, _ := user.NewProc("IsWindowVisible").Call(hwnd)
		if visible == 0 {
			return true
		}
		if text := windowText(hwnd); text != "" && strings.Contains(strings.ToLower(text), needle) {
			found = hwnd
			return false
		}
		return true
	})
	if found == 0 {
		return 0, fmt.Errorf("no visible window matching %q", title)
	}
	return found, nil
}
func (d *Driver) Connect(ctx context.Context) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if d.hwnd != 0 {
		// Connected already: a session reusing this driver (a queue of
		// sequences on one permission prompt) must not start another
		// helper. Close resets the window.
		return nil
	}
	// A failed Close retains the original devices for release retry. Never
	// replace those handles with a new connection while input is unsettled.
	if d.input != nil {
		if err := d.input.Close(); err != nil {
			return fmt.Errorf("release previous Interception input before reconnecting: %w", err)
		}
		d.input = nil
		d.mu.Lock()
		clear(d.held)
		d.mu.Unlock()
	}
	h := d.Window
	if h == 0 {
		var e error
		if h, e = FindWindow(d.Title); e != nil {
			return e
		}
	}
	needed, e := needsElevation(h)
	if e != nil {
		return e
	}
	if needed {
		if d.PermissionNotice != nil {
			d.PermissionNotice("Approve the Windows administrator permission prompt to connect to this target, or cancel to stop the run.")
		}
		remote, err := connectElevated(ctx, h, d.StopKey, d.OnStopKey)
		if err != nil {
			return err
		}
		d.remote = remote
	}
	if !needed {
		d.input, e = openInterception()
		if e != nil {
			return e
		}
	}
	d.hwnd = h
	return nil
}

// Screencap captures the client area and encodes it as PNG too;
// CaptureRaw is the capture alone.
func (d *Driver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	if d.remote != nil {
		return d.remote.Screencap(ctx)
	}
	img, err := d.captureRaw(ctx)
	if err != nil {
		return nil, nil, err
	}
	var b bytes.Buffer
	err = png.Encode(&b, img)
	return img, b.Bytes(), err
}

// CaptureRaw captures the client area without encoding it. Beside the
// elevated helper this process still reads the window itself, as a viewer
// does: a 2560x1440 frame across the helper's pipe held every mouse move
// back behind it, and a fight's camera turned in jerks (live, 2026-11-17).
// A local capture is trusted only while it matches the helper's: the first
// one and one every verifyEvery are taken both ways and compared (a live
// run read a frozen picture of the elevated game here, neither black nor
// the game, and stood still, 2026-11-17); one that does not match, or a
// local capture that fails (a minimized window, which only the helper may
// restore), sends this and every later capture through the helper.
func (d *Driver) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	if d.remote == nil {
		return d.captureRaw(ctx)
	}
	if !d.CapturesLocally() {
		return d.remoteRaw(ctx)
	}
	img, err := d.captureClient(ctx, nil, false)
	if err != nil {
		d.useRemote()
		return d.remoteRaw(ctx)
	}
	d.mu.Lock()
	due := d.verifiedAt.IsZero() || time.Since(d.verifiedAt) >= verifyEvery
	d.mu.Unlock()
	if !due {
		return img, nil
	}
	remote, err := d.remoteRaw(ctx)
	if err != nil {
		return nil, err
	}
	if !sameFrame(img, remote) {
		d.useRemote()
		return remote, nil
	}
	d.mu.Lock()
	d.verifiedAt = time.Now()
	d.mu.Unlock()
	return remote, nil
}

// verifyEvery is how often a local capture is checked against the
// helper's.
const verifyEvery = 5 * time.Second

// remoteRaw is a raw capture through the elevated helper.
func (d *Driver) remoteRaw(ctx context.Context) (*image.RGBA, error) {
	if rc, ok := d.remote.(bridge.RawCapturer); ok {
		return rc.CaptureRaw(ctx)
	}
	img, _, err := d.remote.Screencap(ctx)
	if err != nil {
		return nil, err
	}
	return packRGBA(img), nil
}

func (d *Driver) captureRaw(ctx context.Context) (*image.RGBA, error) {
	return d.captureClient(ctx, nil, true)
}

// captureClient captures the client area into dst when it has the
// client's size (a new image otherwise). restore brings a minimized
// window back first; a viewer, which must send the window nothing, passes
// false and gets an error for a minimized window instead.
func (d *Driver) captureClient(ctx context.Context, dst *image.RGBA, restore bool) (*image.RGBA, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if d.hwnd == 0 {
		return nil, fmt.Errorf("window is not connected")
	}
	var wr rect
	if ok, _, _ := user.NewProc("GetWindowRect").Call(d.hwnd, uintptr(unsafe.Pointer(&wr))); ok == 0 {
		return nil, fmt.Errorf("target window no longer exists")
	}
	// A minimized window has no client area. This process may be the
	// elevated helper, the only one Windows lets restore an elevated game
	// (an unelevated caller's ShowWindow is refused); a full-screen game
	// minimizes itself whenever it loses the foreground (2026-10-27).
	if restore {
		restoreMinimized(ctx, d.hwnd)
	} else if iconic, _, _ := user.NewProc("IsIconic").Call(d.hwnd); iconic != 0 {
		return nil, fmt.Errorf("window is minimized")
	}
	var r rect
	if ok, _, _ := user.NewProc("GetClientRect").Call(d.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return nil, fmt.Errorf("GetClientRect failed")
	}
	w, h := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || h <= 0 || w*h > 32_000_000 {
		return nil, fmt.Errorf("window has invalid dimensions")
	}
	dc, _, _ := user.NewProc("GetDC").Call(d.hwnd)
	if dc == 0 {
		return nil, fmt.Errorf("GetDC failed")
	}
	defer user.NewProc("ReleaseDC").Call(d.hwnd, dc)
	mem, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
	if mem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer gdi.NewProc("DeleteDC").Call(mem)
	bmp, _, _ := gdi.NewProc("CreateCompatibleBitmap").Call(dc, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer gdi.NewProc("DeleteObject").Call(bmp)
	old, _, _ := gdi.NewProc("SelectObject").Call(mem, bmp)
	ok, _, _ := user.NewProc("PrintWindow").Call(d.hwnd, mem, 3)
	if ok == 0 {
		ok, _, _ = gdi.NewProc("BitBlt").Call(mem, 0, 0, uintptr(w), uintptr(h), dc, 0, 0, 0x00CC0020)
	}
	gdi.NewProc("SelectObject").Call(mem, old)
	if ok == 0 {
		return nil, fmt.Errorf("PrintWindow and BitBlt failed")
	}
	type bitmapInfo struct {
		Size                   uint32
		Width, Height          int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPels, YPels           int32
		ClrUsed, ClrImportant  uint32
	}
	info := bitmapInfo{Size: 40, Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	img := dst
	if img == nil || img.Rect != image.Rect(0, 0, w, h) || img.Stride != 4*w {
		img = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	lines, _, _ := gdi.NewProc("GetDIBits").Call(dc, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&img.Pix[0])), uintptr(unsafe.Pointer(&info)), 0)
	if lines != uintptr(h) {
		return nil, fmt.Errorf("GetDIBits failed")
	}
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+2] = img.Pix[i+2], img.Pix[i]
		img.Pix[i+3] = 255
	}
	return img, nil
}
