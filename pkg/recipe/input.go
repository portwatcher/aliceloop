package recipe

import (
	"fmt"
	"strings"
)

// MaxWheelNotches bounds one wheel step. Scrolling until something appears
// belongs in a guarded choice or a wait_until between short scrolls, not in a
// long blind scroll.
const MaxWheelNotches = 100

// IsMouseButton reports whether a key name presses a mouse button.
func IsMouseButton(key string) bool {
	switch strings.ToUpper(key) {
	case "LMB", "RMB", "MMB", "MOUSE_LEFT", "MOUSE_RIGHT", "MOUSE_MIDDLE":
		return true
	}
	return false
}

// PressedKey is the upper-case key a press or release step acts on; mouse
// steps without a key use LMB.
func (s Step) PressedKey() string {
	if s.Key == "" && strings.HasPrefix(s.Action, "mouse_") {
		return "LMB"
	}
	return strings.ToUpper(s.Key)
}

// WheelAt reports whether a wheel step names a position. Without x and y the
// wheel turns wherever the cursor is.
func (s Step) WheelAt() bool { return s.X != 0 || s.Y != 0 }

func (s Step) validateWheel() error {
	if s.DY == 0 || s.DY < -MaxWheelNotches || s.DY > MaxWheelNotches {
		return fmt.Errorf("wheel needs dy in notches, 1–%d either way (positive scrolls down)", MaxWheelNotches)
	}
	if s.DX != 0 || s.DurationMS != 0 || s.Repeat != 0 || s.Key != "" {
		return fmt.Errorf("wheel takes dy, optional x and y, and interval_ms between notches; not dx, duration_ms, repeat, or key")
	}
	if s.X < 0 || s.Y < 0 {
		return fmt.Errorf("wheel position cannot be negative")
	}
	return nil
}

func (t Target) android() bool {
	return t.Platform == "android" || t.Driver == "adb" || t.Driver == "maa_adb"
}

// validateStepTarget rejects inputs the target platform cannot perform.
func (r Recipe) validateStepTarget(s Step) error {
	if err := r.validateTextRelationTarget(s); err != nil {
		return err
	}
	if err := r.validateMatchTarget(s); err != nil {
		return err
	}
	if !r.Target.android() || r.Target.Driver == "sim" {
		return nil
	}
	switch s.Action {
	case "wheel":
		if !s.WheelAt() {
			return fmt.Errorf("wheel on android needs x and y: a touch screen has no cursor, so the scroll becomes a swipe from that point")
		}
	case "mouse_down", "mouse_up":
		return fmt.Errorf("%s needs a windows target; android has no mouse buttons", s.Action)
	}
	return nil
}
