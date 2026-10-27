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
// ship: the simulator, the permission-scoped elevated Windows helper, and the
// retained console adapter. Real ADB and unelevated Win32 targets should use
// Maa's own controllers instead.
//
// Maa calls these methods from its worker threads without a context; Ctx
// bounds every driver call and Stop cancels it. The last driver error is kept
// for evidence because the callback protocol carries only a boolean.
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
}

var _ maa.CustomController = (*DriverController)(nil)

// LastError is the most recent driver failure reported to Maa as false.
func (c *DriverController) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

func (c *DriverController) call(f func(context.Context) error) bool {
	return c.callFrom(nil, f)
}

// callFrom bounds one driver call by CallTimeout under parent, or under
// the controller's own context when parent is nil.
func (c *DriverController) callFrom(parent context.Context, f func(context.Context) error) bool {
	if parent == nil {
		parent = c.Ctx
	}
	if parent == nil {
		parent = context.Background()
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
// keep their connect context as the connection's lifetime (the console
// adapter cancels every later call when it ends), and an elevated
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

// Screencap waits FailureBackoff after a failure before reporting it: Maa
// retries a failed screencap at once until the node times out, which
// against a remote driver (the console adapter opens a connection per
// call) would exhaust the local ports within seconds.
func (c *DriverController) Screencap() (image.Image, bool) {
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
	if !ok || img == nil {
		backoff := c.FailureBackoff
		if backoff == 0 {
			backoff = 200 * time.Millisecond
		}
		parent := c.Ctx
		if parent == nil {
			parent = context.Background()
		}
		_ = bridge.Wait(parent, backoff)
		return nil, false
	}
	return img, true
}

func (c *DriverController) Click(x, y int32) bool {
	return c.call(func(ctx context.Context) error { return c.Driver.Tap(ctx, int(x), int(y)) })
}

func (c *DriverController) Swipe(x1, y1, x2, y2, duration int32) bool {
	return c.call(func(ctx context.Context) error {
		return c.Driver.Swipe(ctx, int(x1), int(y1), int(x2), int(y2), int(duration))
	})
}

// Touch contacts have no driver equivalent; pipelines use Click and Swipe.
func (c *DriverController) TouchDown(int32, int32, int32, int32) bool {
	return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
}
func (c *DriverController) TouchMove(int32, int32, int32, int32) bool {
	return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
}
func (c *DriverController) TouchUp(int32) bool {
	return c.fail(fmt.Errorf("touch contacts are not supported by %s", c.Driver.Name()))
}

func (c *DriverController) ClickKey(code int32) bool {
	key, err := c.keyName(code)
	if err != nil {
		return c.fail(err)
	}
	return c.call(func(ctx context.Context) error { return c.Driver.KeyTap(ctx, key) })
}

// HoldKey presses one key for ms milliseconds through the driver's own
// finite hold, which needs no KeyToggle (the console adapter has none).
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
	return c.call(func(ctx context.Context) error {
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
	return c.call(func(ctx context.Context) error { return t.InputText(ctx, text) })
}

// Scroll follows Maa's convention (positive dy scrolls up, 120 per notch);
// AliceLoop wheel notches are positive downward.
func (c *DriverController) Scroll(dx, dy int32) bool {
	w, ok := c.Driver.(bridge.WheelInput)
	if !ok || dx != 0 || dy == 0 || dy%120 != 0 {
		return c.fail(fmt.Errorf("%s supports vertical wheel notches of 120 only", c.Driver.Name()))
	}
	return c.call(func(ctx context.Context) error { return w.Wheel(ctx, nil, int(-dy/120)) })
}

func (c *DriverController) RelativeMove(dx, dy int32) bool {
	return c.call(func(ctx context.Context) error { return c.Driver.MouseMoveRel(ctx, int(dx), int(dy)) })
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
