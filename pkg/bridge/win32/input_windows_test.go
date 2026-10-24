//go:build windows

package win32

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestSendInputABIAndKeyboardUnion(t *testing.T) {
	var in systemInput
	var key keyboardInput
	size, offset, extra := uintptr(28), uintptr(4), uintptr(12)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		size, offset, extra = 40, 8, 16
	}
	if unsafe.Sizeof(in) != size || unsafe.Offsetof(in.Data) != offset || unsafe.Offsetof(key.ExtraInfo) != extra {
		t.Fatalf("Windows INPUT layout: size=%d, union=%d, keyboard extra=%d", unsafe.Sizeof(in), unsafe.Offsetof(in.Data), unsafe.Offsetof(key.ExtraInfo))
	}
	key = keyboardInput{Scan: 0x48, Flags: keyScanCode | keyExtended | keyUp, ExtraInfo: 123}
	in = keyboardEvent(key)
	if in.Type != inputKeyboard || *(*keyboardInput)(unsafe.Pointer(&in.Data)) != key {
		t.Fatalf("keyboard event was not preserved in INPUT union: %+v", in)
	}
}

func TestKeyboardScanCodes(t *testing.T) {
	for _, name := range []string{"W", "A", "S", "D", "SPACE", "SHIFT", "CTRL", "ALT", "ENTER", "F1", "UP", "DOWN", "LEFT", "RIGHT"} {
		t.Run(name, func(t *testing.T) {
			vk, err := KeyCode(name)
			if err != nil {
				t.Fatal(err)
			}
			key, err := keyboardScanCode(vk)
			if err != nil || key.VK != 0 || key.Scan == 0 || key.Flags&keyScanCode == 0 {
				t.Fatalf("scan-code input: %+v, error=%v", key, err)
			}
			extended := name == "UP" || name == "DOWN" || name == "LEFT" || name == "RIGHT"
			if (key.Flags&keyExtended != 0) != extended {
				t.Fatalf("extended key flag: %+v", key)
			}
		})
	}
	if _, err := keyboardScanCode(0); err == nil {
		t.Fatal("unmapped key accepted")
	}
	for _, btn := range []string{"LMB", "RMB", "MMB"} {
		vk, err := KeyCode(btn)
		if err != nil {
			t.Fatal(err)
		}
		in, err := keyboardScanCode(vk)
		if err != nil || in.VK != uint16(vk) || !isMouseButtonVK(int(in.VK)) {
			t.Fatalf("mouse button %s mapping failed: %+v %v", btn, in, err)
		}
		if mouseButtonFlag(vk, false) == 0 || mouseButtonFlag(vk, true) == 0 || mouseButtonFlag(vk, false) == mouseButtonFlag(vk, true) {
			t.Fatalf("invalid mouse button flags for %s", btn)
		}
	}
}

// Fake only the OS boundary: these tests never change focus or inject input
// into applications running on the test machine.
func TestKeyboardHoldAlwaysReleasesSameScanCode(t *testing.T) {
	for _, scenario := range []string{"complete", "cancel", "focus lost", "release fails"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			foreground, focusCalls := true, 0
			var sent []keyboardInput
			releaseErr := errors.New("release rejected")
			k := keyboardController{
				focus:      func() error { focusCalls++; return nil },
				foreground: func() bool { return foreground },
				scan: func(vk int) (keyboardInput, error) {
					if vk != 'W' {
						t.Fatalf("virtual key=%d", vk)
					}
					return keyboardInput{Scan: 0x11, Flags: keyScanCode}, nil
				},
				send: func(key keyboardInput) error {
					sent = append(sent, key)
					if key.Flags&keyUp != 0 && scenario == "release fails" {
						return releaseErr
					}
					if key.Flags&keyUp == 0 {
						switch scenario {
						case "cancel":
							cancel()
						case "focus lost":
							foreground = false
						}
					}
					return nil
				},
			}
			duration := 0
			if scenario == "cancel" || scenario == "focus lost" {
				duration = 300000
			}
			err := k.hold(ctx, "w", duration)
			switch scenario {
			case "complete":
				if err != nil {
					t.Fatal(err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation=%v", err)
				}
			case "focus lost":
				if err == nil || !strings.Contains(err.Error(), "lost focus") {
					t.Fatalf("focus loss=%v", err)
				}
			case "release fails":
				if !errors.Is(err, releaseErr) {
					t.Fatalf("release failure=%v", err)
				}
			}
			if len(sent) != 2 || sent[0].Scan != 0x11 || sent[0].Flags != keyScanCode || sent[1].Scan != sent[0].Scan || sent[1].Flags != keyScanCode|keyUp {
				t.Fatalf("key-down/key-up pair=%+v", sent)
			}
			if focusCalls != 1 {
				t.Fatal("release must not refocus a different window")
			}
		})
	}
}

func TestKeyboardDoesNotSendOnPreparationFailure(t *testing.T) {
	for _, scenario := range []string{"cancelled", "unknown key", "invalid duration", "no scan", "focus refused", "cancelled while focusing", "down rejected"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls, name, duration := 0, "W", 1
			failure := errors.New(scenario)
			k := keyboardController{
				focus: func() error {
					if scenario == "focus refused" {
						return failure
					}
					if scenario == "cancelled while focusing" {
						cancel()
					}
					return nil
				},
				foreground: func() bool { return true },
				scan: func(int) (keyboardInput, error) {
					if scenario == "no scan" {
						return keyboardInput{}, failure
					}
					return keyboardInput{Scan: 0x11, Flags: keyScanCode}, nil
				},
				send: func(keyboardInput) error { calls++; return failure },
			}
			switch scenario {
			case "cancelled":
				cancel()
			case "unknown key":
				name = "not-a-key"
			case "invalid duration":
				duration = -1
			}
			if err := k.hold(ctx, name, duration); err == nil {
				t.Fatal("preparation failure was ignored")
			}
			want := 0
			if scenario == "down rejected" {
				want = 1
			}
			if calls != want {
				t.Fatalf("sent %d events, want %d", calls, want)
			}
		})
	}
}

func TestKeyboardHoldReleasesDuringWait(t *testing.T) {
	for _, scenario := range []string{"cancel", "focus lost"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var foreground atomic.Bool
			foreground.Store(true)
			started, released := make(chan struct{}), make(chan struct{})
			k := keyboardController{
				focus: func() error { return nil }, foreground: foreground.Load,
				scan: func(int) (keyboardInput, error) {
					return keyboardInput{Scan: 0x11, Flags: keyScanCode}, nil
				},
				send: func(key keyboardInput) error {
					if key.Flags&keyUp == 0 {
						close(started)
					} else {
						close(released)
					}
					return nil
				},
			}
			done := make(chan error, 1)
			go func() { done <- k.hold(ctx, "W", 300000) }()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("key-down did not start")
			}
			if scenario == "cancel" {
				cancel()
			} else {
				foreground.Store(false)
			}
			select {
			case err := <-done:
				if err == nil || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("key hold did not respond to %s: %v", scenario, err)
				}
			case <-time.After(500 * time.Millisecond):
				t.Fatal("held key was not released promptly")
			}
			select {
			case <-released:
			default:
				t.Fatal("key-up was not sent")
			}
		})
	}
}
