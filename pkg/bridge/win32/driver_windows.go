//go:build windows

package win32

import (
	"bytes"
	"context"
	"errors"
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
	h := d.Window
	if h == 0 {
		var e error
		if h, e = FindWindow(d.Title); e != nil {
			return e
		}
	}
	d.hwnd = h
	needed, e := needsElevation(h)
	if e != nil {
		return e
	}
	if needed {
		if d.PermissionNotice != nil {
			d.PermissionNotice("Approve the Windows administrator permission prompt to connect to this target, or cancel to stop the run.")
		}
		remote, err := connectElevated(ctx, h)
		if err != nil {
			return err
		}
		d.remote = remote
	}
	return e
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

// CaptureRaw captures the client area without encoding it; through the
// elevated helper the frame crosses the pipe as raw pixels.
func (d *Driver) CaptureRaw(ctx context.Context) (*image.RGBA, error) {
	if d.remote != nil {
		if rc, ok := d.remote.(bridge.RawCapturer); ok {
			return rc.CaptureRaw(ctx)
		}
		img, _, err := d.remote.Screencap(ctx)
		if err != nil {
			return nil, err
		}
		return packRGBA(img), nil
	}
	return d.captureRaw(ctx)
}

func (d *Driver) captureRaw(ctx context.Context) (*image.RGBA, error) {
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
	restoreMinimized(ctx, d.hwnd)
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
	img := image.NewRGBA(image.Rect(0, 0, w, h))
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
func (d *Driver) post(msg, w, l uintptr) error {
	ok, _, e := user.NewProc("PostMessageW").Call(d.hwnd, msg, w, l)
	if ok == 0 {
		return fmt.Errorf("PostMessageW: %w", e)
	}
	return nil
}
func packed(x, y int) uintptr { return uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16) }
func (d *Driver) Tap(ctx context.Context, x, y int) error {
	if d.remote != nil {
		if ec, ok := d.remote.(*elevatedController); ok && d.InputMethod == 1 {
			_, err := ec.call(ctx, controllerRequest{Operation: "tap", X: x, Y: y, Milliseconds: 1})
			return err
		}
		return d.remote.Tap(ctx, x, y)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if d.InputMethod == 1 {
		return sendForegroundClick(ctx, d.hwnd, x, y)
	}
	if e := d.post(0x201, 1, packed(x, y)); e != nil {
		return e
	}
	return d.post(0x202, 0, packed(x, y))
}

// Swipe drags with the left button. With InputMethod 1 it is foreground
// input through SendInput, as a tap is; otherwise posted messages.
func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) (err error) {
	if d.remote != nil {
		if ec, ok := d.remote.(*elevatedController); ok && d.InputMethod == 1 {
			_, err := ec.call(ctx, controllerRequest{Operation: "swipe", X: x1, Y: y1, X2: x2, Y2: y2, Milliseconds: ms, Foreground: true})
			return err
		}
		return d.remote.Swipe(ctx, x1, y1, x2, y2, ms)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	if d.InputMethod == 1 {
		return sendForegroundDrag(ctx, d.hwnd, x1, y1, x2, y2, ms)
	}
	if e := d.post(0x201, 1, packed(x1, y1)); e != nil {
		return e
	}
	defer func() { err = errors.Join(err, d.post(0x202, 0, packed(x2, y2))) }()
	for i := 1; i <= 20; i++ {
		if e := bridge.Wait(ctx, time.Duration(ms)*time.Millisecond/20); e != nil {
			return e
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := d.post(0x200, 1, packed(x1+(x2-x1)*i/20, y1+(y2-y1)*i/20)); e != nil {
			return e
		}
	}
	return nil
}
func (d *Driver) KeyTap(ctx context.Context, key string) error { return d.KeyHold(ctx, key, 40) }
func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	if d.remote != nil {
		return d.remote.KeyHold(ctx, key, ms)
	}
	keyboard := keyboardController{
		focus:      func() error { return focusInputWindow(d.hwnd) },
		foreground: func() bool { return inputWindowForeground(d.hwnd) },
		scan:       keyboardScanCode, send: sendKeyboardInput,
	}
	return keyboard.hold(ctx, key, ms)
}
func (d *Driver) KeyDown(ctx context.Context, key string) error {
	if d.remote != nil {
		if kt, ok := d.remote.(bridge.KeyToggle); ok {
			return kt.KeyDown(ctx, key)
		}
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	vk, err := KeyCode(key)
	if err != nil {
		return err
	}
	in, err := keyboardScanCode(vk)
	if err != nil {
		return err
	}
	if err = focusedInput(ctx, func() error { return focusInputWindow(d.hwnd) }, func() error { return sendKeyboardInput(in) }); err != nil {
		return err
	}
	d.mu.Lock()
	if d.held == nil {
		d.held = map[string]int{}
	}
	d.held[strings.ToUpper(key)] = vk
	d.mu.Unlock()
	return nil
}
func (d *Driver) KeyUp(ctx context.Context, key string) error {
	if d.remote != nil {
		if kt, ok := d.remote.(bridge.KeyToggle); ok {
			return kt.KeyUp(ctx, key)
		}
	}
	return d.releaseKey(key, sendKeyboardInput)
}

func (d *Driver) releaseKey(key string, send func(keyboardInput) error) error {
	vk, err := KeyCode(key)
	if err != nil {
		return err
	}
	in, err := keyboardScanCode(vk)
	if err != nil {
		return err
	}
	in.Flags |= keyUp
	if err := send(in); err != nil {
		return err
	}
	d.mu.Lock()
	delete(d.held, strings.ToUpper(key))
	d.mu.Unlock()
	return nil
}
func (d *Driver) MouseMoveRel(ctx context.Context, dx, dy int) error {
	if d.remote != nil {
		return d.remote.MouseMoveRel(ctx, dx, dy)
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	in := systemInput{Data: mouseInput{DX: int32(dx), DY: int32(dy), Flags: 1}}
	return focusedInput(ctx, func() error { return focusInputWindow(d.hwnd) }, func() error { return sendSystemInput(&in) })
}
func (d *Driver) Wheel(ctx context.Context, at *image.Point, notches int) error {
	if d.remote != nil {
		if w, ok := d.remote.(bridge.WheelInput); ok {
			return w.Wheel(ctx, at, notches)
		}
		return fmt.Errorf("%s does not support wheel", d.remote.Name())
	}
	wheel := mouseWheel{
		focus: func() error { return focusInputWindow(d.hwnd) },
		move:  func(x, y int) error { return moveCursorToClient(d.hwnd, x, y) },
		send: func(data uint32) error {
			in := systemInput{Data: mouseInput{MouseData: data, Flags: mouseEventWheel}}
			return sendSystemInput(&in)
		},
	}
	return wheel.turn(ctx, at, notches)
}
func (d *Driver) Close() error {
	return d.closeWithRelease(sendKeyboardInput)
}

func (d *Driver) closeWithRelease(send func(keyboardInput) error) error {
	d.mu.Lock()
	var held []string
	for key := range d.held {
		held = append(held, key)
	}
	d.mu.Unlock()
	var failures []error
	for _, key := range held {
		failures = append(failures, d.releaseKey(key, send))
	}
	d.hwnd = 0
	if d.remote != nil {
		failures = append(failures, d.remote.Close())
		d.remote = nil
	}
	return errors.Join(failures...)
}

func (d *Driver) releaseControllerPointer(ctx context.Context, r controllerRequest) error {
	return releaseControllerPointerAt(ctx, d.hwnd, d.InputMethod, r)
}

func releaseControllerPointerAt(ctx context.Context, hwnd uintptr, inputMethod uint64, r controllerRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.Operation == "tap" && (inputMethod == 1 || r.Milliseconds == 1) || r.Operation == "swipe" && (inputMethod == 1 || r.Foreground) {
		return sendKeyboardInput(keyboardInput{VK: 1, Flags: keyUp})
	}
	x, y := r.X, r.Y
	if r.Operation == "swipe" {
		x, y = r.X2, r.Y2
	}
	ok, _, err := user.NewProc("PostMessageW").Call(hwnd, 0x202, 0, packed(x, y))
	if ok == 0 {
		return fmt.Errorf("release pointer: %w", err)
	}
	return nil
}

func (d *Driver) controllerForegroundTap(ctx context.Context, x, y int) error {
	return sendForegroundClick(ctx, d.hwnd, x, y)
}

func (d *Driver) controllerForegroundSwipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	return sendForegroundDrag(ctx, d.hwnd, x1, y1, x2, y2, ms)
}

func (d *Driver) controllerEmergencyRelease() controllerEmergencyRelease {
	// Captured before any worker starts. This path never reads or mutates the
	// Driver while a blocked native operation may still be using its fields.
	hwnd, inputMethod := d.hwnd, d.InputMethod
	return func(ctx context.Context, keys []string, pointer *controllerRequest) error {
		var failures []error
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			vk, err := KeyCode(key)
			if err != nil {
				failures = append(failures, err)
				continue
			}
			in, err := keyboardScanCode(vk)
			if err == nil {
				in.Flags |= keyUp
				err = sendKeyboardInput(in)
			}
			failures = append(failures, err)
		}
		if pointer != nil {
			failures = append(failures, releaseControllerPointerAt(ctx, hwnd, inputMethod, *pointer))
		}
		return errors.Join(failures...)
	}
}
