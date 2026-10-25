// Package adb controls USB and LAN Android devices through the platform-tools CLI.
package adb

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

type Driver struct {
	Path, Serial string
	OCR          bridge.OCRRecognizer
}

func (d *Driver) Name() string { return "adb" }
func (d *Driver) command(ctx context.Context, args ...string) ([]byte, error) {
	path := d.Path
	if path == "" {
		path = "adb"
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, e := cmd.Output()
	if e != nil {
		return nil, fmt.Errorf("adb %s: %w (%s)", args[0], e, strings.TrimSpace(stderr.String()))
	}
	return b, nil
}
func (d *Driver) device(ctx context.Context, args ...string) ([]byte, error) {
	if d.Serial != "" {
		args = append([]string{"-s", d.Serial}, args...)
	}
	return d.command(ctx, args...)
}
func (d *Driver) Connect(ctx context.Context) error {
	if _, _, e := net.SplitHostPort(d.Serial); e == nil {
		b, e := d.command(ctx, "connect", d.Serial)
		if e != nil {
			return e
		}
		if strings.Contains(strings.ToLower(string(b)), "failed") || strings.Contains(strings.ToLower(string(b)), "unable") {
			return fmt.Errorf("adb connect: %s", strings.TrimSpace(string(b)))
		}
	}
	b, e := d.device(ctx, "get-state")
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(b)) != "device" {
		return fmt.Errorf("ADB target is not ready: %s", b)
	}
	return nil
}
func (d *Driver) Screencap(ctx context.Context) (image.Image, []byte, error) {
	b, e := d.device(ctx, "exec-out", "screencap", "-p")
	if e != nil {
		return nil, nil, e
	}
	img, e := png.Decode(bytes.NewReader(b))
	return img, b, e
}
func (d *Driver) RecognizeROI(ctx context.Context, img image.Image, r [4]float64, kind string) (string, []bridge.TextBlock, error) {
	if d.OCR == nil {
		return (bridge.NoOCR{}).RecognizeROI(ctx, img, r, kind)
	}
	return d.OCR.RecognizeROI(ctx, img, r, kind)
}
func (d *Driver) input(ctx context.Context, args ...string) error {
	_, e := d.device(ctx, append([]string{"shell", "input"}, args...)...)
	return e
}
func (d *Driver) Tap(ctx context.Context, x, y int) error {
	return d.input(ctx, "tap", strconv.Itoa(x), strconv.Itoa(y))
}
func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	return d.input(ctx, "swipe", strconv.Itoa(x1), strconv.Itoa(y1), strconv.Itoa(x2), strconv.Itoa(y2), strconv.Itoa(ms))
}
func KeyCode(key string) (int, error) {
	k := strings.ToUpper(key)
	special := map[string]int{"HOME": 3, "BACK": 4, "ENTER": 66, "SPACE": 62, "ESC": 111, "TAB": 61, "UP": 19, "DOWN": 20, "LEFT": 21, "RIGHT": 22, "BACKSPACE": 67}
	if n, ok := special[k]; ok {
		return n, nil
	}
	if len(k) == 1 {
		if k[0] >= 'A' && k[0] <= 'Z' {
			return int(k[0]-'A') + 29, nil
		}
		if k[0] >= '0' && k[0] <= '9' {
			return int(k[0]-'0') + 7, nil
		}
	}
	if strings.HasPrefix(k, "KEYCODE_") {
		n, e := strconv.Atoi(strings.TrimPrefix(k, "KEYCODE_"))
		if e == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("unsupported Android key %q", key)
}
func (d *Driver) KeyTap(ctx context.Context, key string) error {
	n, e := KeyCode(key)
	if e != nil {
		return e
	}
	return d.input(ctx, "keyevent", strconv.Itoa(n))
}

// KeyHold uses Android's duration primitive, which owns both down and up events.
// Older Android builds without --duration must use Maa or touch/swipe controls.
func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	n, e := KeyCode(key)
	if e != nil {
		return e
	}
	if ms < 1 || ms > 300000 {
		return fmt.Errorf("key hold duration must be 1–300000ms")
	}
	help, e := d.device(ctx, "shell", "input")
	if e != nil {
		return e
	}
	if !strings.Contains(string(help), "--duration") {
		return fmt.Errorf("this Android input CLI lacks timed key holds; use MaaFramework or a touch/swipe recipe")
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	// Keep the remote command alive through its paired key-up even if the run is
	// cancelled. The caller cannot issue another action during this bounded hold.
	release, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(ms)*time.Millisecond+5*time.Second)
	defer cancel()
	e = d.input(release, "keyevent", "--duration", strconv.Itoa(ms), strconv.Itoa(n))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return e
}

// A wheel notch becomes a slow swipe of this many pixels. Slow swipes keep
// lists from flinging past the target.
const (
	wheelSwipePixels = 120
	wheelSwipeMS     = 300
)

// WheelSwipe maps wheel notches to a touch swipe starting at the given
// pixel. Scrolling down (positive notches) drags the content up, so the
// finger moves up the screen. A touch screen has no cursor to scroll at.
func WheelSwipe(at *image.Point, notches int) (from, to image.Point, ms int, err error) {
	if at == nil {
		return from, to, 0, fmt.Errorf("a wheel step on Android needs x and y, where the swipe starts")
	}
	if notches == 0 || notches < -100 || notches > 100 {
		return from, to, 0, fmt.Errorf("invalid wheel notches: %d", notches)
	}
	n := max(notches, -notches)
	from = *at
	to = image.Pt(at.X, max(0, at.Y-notches*wheelSwipePixels))
	return from, to, n * wheelSwipeMS, nil
}
func (d *Driver) Wheel(ctx context.Context, at *image.Point, notches int) error {
	from, to, ms, err := WheelSwipe(at, notches)
	if err != nil {
		return err
	}
	return d.Swipe(ctx, from.X, from.Y, to.X, to.Y, ms)
}
func (d *Driver) MouseMoveRel(context.Context, int, int) error {
	return fmt.Errorf("ADB has no relative mouse primitive; use a swipe for camera control")
}
func (d *Driver) InputText(ctx context.Context, text string) error {
	if strings.ContainsAny(text, "\x00\r\n") {
		return fmt.Errorf("ADB text must be a single line")
	}
	text = strings.ReplaceAll(text, " ", "%s")
	text = "'" + strings.ReplaceAll(text, "'", "'\\''") + "'"
	return d.input(ctx, "text", text)
}
func (d *Driver) Close() error { return nil }
