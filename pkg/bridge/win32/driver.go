package win32

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

type Driver struct {
	Title            string
	InputMethod      uint64
	OCR              bridge.OCRRecognizer
	PermissionNotice func(string)
	hwnd             uintptr
	remote           bridge.TargetDriver
	mu               sync.Mutex
	held             map[string]int
}

// Elevated reports whether capture and input use the permission-scoped helper.
func (d *Driver) Elevated() bool { return d.remote != nil }

// RecordInput uses the same integrity level as capture and control. A local
// Raw Input sink cannot observe input consumed by an elevated foreground game.
func (d *Driver) RecordInput(ctx context.Context, stopKey string, emit func(bridge.InputEvent)) error {
	if d.remote != nil {
		if recorder, ok := d.remote.(bridge.InputRecorder); ok {
			return recorder.RecordInput(ctx, stopKey, emit)
		}
		return fmt.Errorf("Windows controller does not support input recording")
	}
	if d.hwnd == 0 {
		return fmt.Errorf("window is not connected")
	}
	return RecordInput(ctx, stopKey, d.hwnd, emit)
}

func (d *Driver) Name() string {
	if d.remote != nil {
		return "win32 (Windows permission approved)"
	}
	return "win32"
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
	keys := map[string]int{"LMB": 1, "MOUSE_LEFT": 1, "RMB": 2, "MOUSE_RIGHT": 2, "MMB": 4, "MOUSE_MIDDLE": 4, "SPACE": 32, "ENTER": 13, "ESC": 27, "TAB": 9, "SHIFT": 16, "CTRL": 17, "ALT": 18, "UP": 38, "DOWN": 40, "LEFT": 37, "RIGHT": 39, "BACKSPACE": 8, "F1": 112, "F2": 113, "F3": 114, "F4": 115, "F5": 116, "F6": 117, "F7": 118, "F8": 119, "F9": 120, "F10": 121, "F11": 122, "F12": 123}
	if n, ok := keys[k]; ok {
		return n, nil
	}
	return 0, fmt.Errorf("unsupported Windows key %q", key)
}

// KeyName maps a Windows virtual-key code back to the recipe key name that
// KeyCode accepts, so recordings replay through the same driver vocabulary.
func KeyName(vk int) (string, bool) {
	if (vk >= 'A' && vk <= 'Z') || (vk >= '0' && vk <= '9') {
		return string(rune(vk)), true
	}
	for _, name := range []string{"LMB", "RMB", "MMB", "SPACE", "ENTER", "ESC", "TAB", "SHIFT", "CTRL", "ALT", "UP", "DOWN", "LEFT", "RIGHT", "BACKSPACE", "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12"} {
		if n, _ := KeyCode(name); n == vk {
			return name, true
		}
	}
	return "", false
}
