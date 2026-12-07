package maaext

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"sync"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/adb"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
)

// DriverController exposes an AliceLoop target driver to Maa as a custom
// controller, so the Tasker can capture and act through drivers Maa does not
// ship: the simulator, and AliceLoop's own Win32 driver with the
// permission-scoped elevated Windows helper. Real ADB and unelevated Win32
// targets should use Maa's own controllers instead.
//
// Maa calls these methods from its worker threads without a context; Ctx
// bounds every driver call and Stop cancels it. The last driver error is kept
// for evidence because the callback protocol carries only a boolean.
//
// A capture is never older than the input before it, as far as pixels can
// tell (docs/contract.md N9): see Screencap.
type DriverController struct {
	Driver bridge.TargetDriver
	// Android selects Android key codes for ClickKey/KeyDown/KeyUp; otherwise
	// key codes are Windows virtual-key codes.
	Android bool
	Ctx     context.Context
	// CallTimeout bounds one driver call (default 30s).
	CallTimeout time.Duration
	// FailureBackoff delays a failed screencap's report (default 200ms;
	// negative disables it).
	FailureBackoff time.Duration

	mu        sync.Mutex
	connected bool
	lastErr   error
	// last is the newest capture; sent says an input went out after it.
	last image.Image
	sent bool
	// hover is where the next wheel turn goes, in window pixels: Maa's
	// Scroll action moves the pointer to its target with a contact-less
	// TouchMove before it scrolls.
	hover *image.Point
}

// A capture after an input that is pixel-identical to the last capture
// before it is taken again, staleCaptures times at most, staleWait apart.
const (
	staleCaptures = 5
	staleWait     = 50 * time.Millisecond
)

var _ maa.CustomController = (*DriverController)(nil)

// LastError is the most recent driver failure reported to Maa as false.
func (c *DriverController) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// lastSize is the size of the newest capture, in the driver's own pixels.
func (c *DriverController) lastSize() (image.Point, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == nil {
		return image.Point{}, false
	}
	return c.last.Bounds().Size(), true
}

func (c *DriverController) call(f func(context.Context) error) bool {
	return c.callFrom(nil, f)
}

// callFrom bounds one driver call by CallTimeout under parent, or under
// the controller's own context when parent is nil.
func (c *DriverController) callFrom(parent context.Context, f func(context.Context) error) bool {
	if parent == nil {
		parent = c.parent()
	}
	limit := c.CallTimeout
	if limit <= 0 {
		limit = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	err := f(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.lastErr = err
		return false
	}
	return true
}

func (c *DriverController) fail(err error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastErr = err
	return false
}

// Connect passes the run's context itself, without CallTimeout: drivers
// keep their connect context as the connection's lifetime, and an elevated
// connection waits for the owner's permission prompt.
func (c *DriverController) Connect() bool {
	parent := c.Ctx
	if parent == nil {
		parent = context.Background()
	}
	err := c.Driver.Connect(parent)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.lastErr = err
	}
	c.connected = err == nil
	return c.connected
}

func (c *DriverController) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected
}

// Close ends the driver's connection. It is the only release of a key or
// button still down, which on Windows would otherwise outlive the process
// (2026-11-02: a probe that only destroyed Maa's controller left J and the
// left button down system-wide), and it ends an elevated helper. The owner
// of the connection calls it once Maa's controller is gone.
func (c *DriverController) Close() error {
	c.mu.Lock()
	c.connected = false
	c.mu.Unlock()
	return c.Driver.Close()
}

func (c *DriverController) RequestUUID() (string, bool) {
	return "aliceloop:" + c.Driver.Name(), true
}

// GetFeature asks Maa for plain clicks and key taps; the driver owns press
// and release timing.
func (c *DriverController) GetFeature() maa.ControllerFeature { return maa.ControllerFeatureNone }

func (c *DriverController) StartApp(string) bool {
	return c.fail(fmt.Errorf("start_app is not supported by %s", c.Driver.Name()))
}
func (c *DriverController) StopApp(string) bool {
	return c.call(func(ctx context.Context) error { return c.StopTarget(ctx) })
}

// StopTarget terminates the target application through the driver (an
// elevated game through the elevated helper), so an unattended run can
// close the game without another permission prompt.
func (c *DriverController) StopTarget(ctx context.Context) error {
	s, ok := c.Driver.(bridge.AppStopper)
	if !ok {
		return fmt.Errorf("stop_app is not supported by %s", c.Driver.Name())
	}
	return s.StopApp(ctx)
}

// Screencap serves the next frame. After an input, a frame identical to the
// last one before the input may be older than the input: a game that has not
// redrawn yet, a capture path that delivers its last frame. A next list
// judging it would re-enter the node that just acted (the bench's latency-2:
// 传送 tapped, the old page matched Teleport again, and the fresh frame of its
// AliceRequire no longer showed 传送), so it is captured again, within a bound;
// an input that changed nothing gets the same frame after the bound. A frame
// that differs passes at once. AliceRequire's hold, move and macro hooks do
// not count: an observed macro's watch reacts on every frame.
//
// It waits FailureBackoff after a failure before reporting it: Maa retries a
// failed screencap at once until the node times out, which against a driver
// that opened a connection per call exhausted the local ports within seconds
// (2026-10-27).
func (c *DriverController) Screencap() (image.Image, bool) {
	c.mu.Lock()
	last, sent := c.last, c.sent
	c.sent = false
	c.mu.Unlock()
	stale := sent && last != nil
	var before uint64
	if stale {
		// Before the capture: a driver may reuse its buffer.
		before = frameKey(last)
	}
	img, ok := c.capture()
	for i := 0; ok && stale && i < staleCaptures && frameKey(img) == before; i++ {
		if bridge.Wait(c.parent(), staleWait) != nil {
			break
		}
		img, ok = c.capture()
	}
	if !ok {
		backoff := c.FailureBackoff
		if backoff == 0 {
			backoff = 200 * time.Millisecond
		}
		_ = bridge.Wait(c.parent(), backoff)
		return nil, false
	}
	c.mu.Lock()
	c.last = img
	c.mu.Unlock()
	return img, true
}

// capture is one driver capture.
func (c *DriverController) capture() (image.Image, bool) {
	var img image.Image
	ok := c.call(func(ctx context.Context) error {
		var err error
		if rc, ok := c.Driver.(bridge.RawCapturer); ok {
			// Maa takes a raw buffer, so the PNG Screencap also makes is
			// wasted; through the elevated helper it cost ~0.3 s a frame.
			var raw *image.RGBA
			if raw, err = rc.CaptureRaw(ctx); err == nil && raw != nil {
				img = raw
			}
			return err
		}
		img, _, err = c.Driver.Screencap(ctx)
		return err
	})
	return img, ok && img != nil
}

// parent is the context of the controller's waits.
func (c *DriverController) parent() context.Context {
	if c.Ctx != nil {
		return c.Ctx
	}
	return context.Background()
}

// input is call for an input that may change the screen: the next capture
// must not be older than it (Screencap).
func (c *DriverController) input(f func(context.Context) error) bool {
	ok := c.call(f)
	if ok {
		c.mu.Lock()
		c.sent = true
		c.mu.Unlock()
	}
	return ok
}

func (c *DriverController) Click(x, y int32) bool {
	return c.input(func(ctx context.Context) error { return c.Driver.Tap(ctx, int(x), int(y)) })
}

func (c *DriverController) Swipe(x1, y1, x2, y2, duration int32) bool {
	return c.input(func(ctx context.Context) error {
		return c.Driver.Swipe(ctx, int(x1), int(y1), int(x2), int(y2), int(duration))
	})
}

// Touch contacts have no driver equivalent; pipelines use Click and Swipe.
func (c *DriverController) TouchDown(int32, int32, int32, int32) bool {
	return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
}
// TouchMove without a contact down is how Maa places a Scroll action's
// target (already mapped to window pixels) before the wheel turns; the
// point is kept for that wheel turn. Without it the wheel turned wherever
// the last click left the cursor, which on 2026-12-08 was the side menu of
// ZZZ's handbook, not the list a recipe scrolled.
func (c *DriverController) TouchMove(contact, x, y, _ int32) bool {
	if contact != 0 {
		return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
	}
	c.mu.Lock()
	c.hover = &image.Point{X: int(x), Y: int(y)}
	c.mu.Unlock()
	return true
}
func (c *DriverController) TouchUp(int32) bool {
	return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
}

func (c *DriverController) ClickKey(code int32) bool {
	key, err := c.keyName(code)
	if err != nil {
		return c.fail(err)
	}
	return c.input(func(ctx context.Context) error { return c.Driver.KeyTap(ctx, key) })
}

// HoldKey presses one key for ms milliseconds through the driver's own
// finite hold, which needs no KeyToggle.
func (c *DriverController) HoldKey(code, ms int) error {
	key, err := c.keyName(int32(code))
	if err != nil {
		c.fail(err)
		return err
	}
	if !c.call(func(ctx context.Context) error { return c.Driver.KeyHold(ctx, key, ms) }) {
		return fmt.Errorf("hold %s for %d ms: %w", key, ms, c.LastError())
	}
	return nil
}

func (c *DriverController) KeyDown(code int32) bool { return c.toggle(code, true) }
func (c *DriverController) KeyUp(code int32) bool   { return c.toggle(code, false) }

func (c *DriverController) toggle(code int32, down bool) bool {
	key, err := c.keyName(code)
	if err != nil {
		return c.fail(err)
	}
	t, ok := c.Driver.(bridge.KeyToggle)
	if !ok {
		return c.fail(fmt.Errorf("%s cannot hold keys", c.Driver.Name()))
	}
	return c.input(func(ctx context.Context) error {
		if down {
			return t.KeyDown(ctx, key)
		}
		return t.KeyUp(ctx, key)
	})
}

func (c *DriverController) InputText(text string) bool {
	t, ok := c.Driver.(bridge.TextInput)
	if !ok {
		return c.fail(fmt.Errorf("%s does not support text input", c.Driver.Name()))
	}
	return c.input(func(ctx context.Context) error { return t.InputText(ctx, text) })
}

// Scroll follows Maa's convention (positive dy scrolls up, 120 per notch);
// AliceLoop wheel notches are positive downward. The wheel turns at the
// point the TouchMove before it placed, else wherever the cursor is.
func (c *DriverController) Scroll(dx, dy int32) bool {
	c.mu.Lock()
	at := c.hover
	c.hover = nil
	c.mu.Unlock()
	w, ok := c.Driver.(bridge.WheelInput)
	if !ok || dx != 0 || dy == 0 || dy%120 != 0 {
		return c.fail(fmt.Errorf("%s supports vertical wheel notches of 120 only", c.Driver.Name()))
	}
	return c.input(func(ctx context.Context) error { return w.Wheel(ctx, at, int(-dy/120)) })
}

func (c *DriverController) RelativeMove(dx, dy int32) bool {
	return c.input(func(ctx context.Context) error { return c.Driver.MouseMoveRel(ctx, int(dx), int(dy)) })
}

func (c *DriverController) Shell(string, int64) (string, bool) {
	return "", c.fail(fmt.Errorf("shell is not supported by %s", c.Driver.Name()))
}

func (c *DriverController) Inactive() bool { return true }

func (c *DriverController) GetInfo() (string, bool) {
	b, err := json.Marshal(map[string]string{"driver": c.Driver.Name()})
	return string(b), err == nil
}

// keyName maps a pipeline key code back to the driver's key names, so a
// pipeline written for Maa's own Win32 or ADB controller drives the same keys.
func (c *DriverController) keyName(code int32) (string, error) {
	lookup := win32.KeyCode
	if c.Android {
		lookup = adb.KeyCode
	}
	for _, name := range keyNames {
		if n, err := lookup(name); err == nil && int32(n) == code {
			return name, nil
		}
	}
	if c.Android && code >= 0 {
		return fmt.Sprintf("KEYCODE_%d", code), nil
	}
	return "", fmt.Errorf("key code %d has no driver key name", code)
}

var keyNames = func() []string {
	names := []string{"SPACE", "ENTER", "ESC", "TAB", "SHIFT", "CTRL", "ALT", "UP", "DOWN", "LEFT", "RIGHT", "BACKSPACE", "LMB", "RMB", "MMB", "HOME", "BACK"}
	for r := 'A'; r <= 'Z'; r++ {
		names = append(names, string(r))
	}
	for r := '0'; r <= '9'; r++ {
		names = append(names, string(r))
	}
	for i := 1; i <= 12; i++ {
		names = append(names, fmt.Sprintf("F%d", i))
	}
	return names
}()
