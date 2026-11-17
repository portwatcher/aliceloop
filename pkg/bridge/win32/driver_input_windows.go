//go:build windows

package win32

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

func (d *Driver) Tap(ctx context.Context, x, y int) error {
	if d.remote != nil {
		return d.remote.Tap(ctx, x, y)
	}
	return d.foregroundClick(ctx, x, y)
}

func (d *Driver) Swipe(ctx context.Context, x1, y1, x2, y2, ms int) error {
	if d.remote != nil {
		return d.remote.Swipe(ctx, x1, y1, x2, y2, ms)
	}
	return d.foregroundDrag(ctx, x1, y1, x2, y2, ms)
}

func (d *Driver) KeyTap(ctx context.Context, key string) error { return d.KeyHold(ctx, key, 40) }

func (d *Driver) KeyHold(ctx context.Context, key string, ms int) error {
	if d.remote != nil {
		return d.remote.KeyHold(ctx, key, ms)
	}
	k := keyboardController{
		focus:      d.focusInputWindow,
		foreground: func() bool { return inputWindowForeground(d.hwnd) },
		scan:       keyboardScanCode, send: d.sendKeyboardInput,
	}
	return k.hold(ctx, key, ms)
}

func (d *Driver) KeyDown(ctx context.Context, key string) error {
	if d.remote != nil {
		return d.remote.(bridge.KeyToggle).KeyDown(ctx, key)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	vk, err := KeyCode(key)
	if err != nil {
		return err
	}
	in, err := keyboardScanCode(vk)
	if err != nil {
		return err
	}
	if err := focusedInput(ctx, d.focusInputWindow, func() error { return d.sendKeyboardInput(in) }); err != nil {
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
		return d.remote.(bridge.KeyToggle).KeyUp(ctx, key)
	}
	return d.releaseKey(key, d.sendKeyboardInput)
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
	m := mouseMotion{
		focus: d.focusInputWindow,
		send: func(dx, dy int) error {
			if !inputWindowForeground(d.hwnd) {
				return fmt.Errorf("target window lost focus during a mouse move")
			}
			return d.sendMouseInput(mouseInput{DX: int32(dx), DY: int32(dy)})
		},
		wait: func(ctx context.Context, duration time.Duration) error {
			return waitKeyboardHold(ctx, duration, func() bool { return inputWindowForeground(d.hwnd) })
		},
	}
	return m.move(ctx, dx, dy)
}

// MouseGlide moves the mouse by dx, dy spread over ms milliseconds on a
// goroutine of its own, returning at once (glide.go): in the elevated
// helper, so that a capture on the pipe does not hold the camera's turn.
// A move while the game is not in the foreground is dropped.
func (d *Driver) MouseGlide(ctx context.Context, dx, dy, ms int) error {
	if d.remote != nil {
		if g, ok := d.remote.(mouseGlider); ok {
			return g.MouseGlide(ctx, dx, dy, ms)
		}
		return d.remote.MouseMoveRel(ctx, dx, dy)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.Lock()
	if d.glide == nil {
		d.glide = newGlider(func(dx, dy int) error {
			if !inputWindowForeground(d.hwnd) {
				return nil
			}
			return d.sendMouseInput(mouseInput{DX: int32(dx), DY: int32(dy)})
		})
	}
	g := d.glide
	d.mu.Unlock()
	return g.add(dx, dy, time.Duration(ms)*time.Millisecond)
}

// MoveSmooth is a relative move that does not wait: through the elevated
// helper the moves add up and go as glides over the time they built up in,
// so a capture on the pipe neither holds the caller nor stops the camera
// mid-turn; without the helper it is MouseMoveRel. A failed glide is
// reported by a later call.
func (d *Driver) MoveSmooth(ctx context.Context, dx, dy int) error {
	g, ok := d.remote.(mouseGlider)
	if d.remote == nil || !ok {
		return d.MouseMoveRel(ctx, dx, dy)
	}
	d.mu.Lock()
	if d.move == nil {
		d.move = &mover{send: func(ctx context.Context, dx, dy int, dur time.Duration) error {
			return g.MouseGlide(ctx, dx, dy, int(dur/time.Millisecond))
		}}
	}
	m := d.move
	d.mu.Unlock()
	return m.move(dx, dy)
}

// SmoothMoves says MoveSmooth does not wait on the elevated helper's pipe.
func (d *Driver) SmoothMoves() bool {
	_, ok := d.remote.(mouseGlider)
	return d.remote != nil && ok
}

func (d *Driver) Wheel(ctx context.Context, at *image.Point, notches int) error {
	if d.remote != nil {
		return d.remote.(bridge.WheelInput).Wheel(ctx, at, notches)
	}
	w := mouseWheel{
		focus: d.focusInputWindow, move: d.moveCursorAbsolute,
		send: func(data uint32) error {
			return d.sendMouseInput(mouseInput{State: 0x400, Rolling: int16(int32(data))})
		},
	}
	return w.turn(ctx, at, notches)
}

func (d *Driver) Close() error {
	d.stopGlide()
	err := d.closeWithRelease(d.sendKeyboardInput)
	if d.input != nil {
		closeErr := d.input.Close()
		err = errors.Join(err, closeErr)
		if closeErr == nil {
			d.input = nil
			d.mu.Lock()
			clear(d.held)
			d.mu.Unlock()
		}
	}
	return err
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

func (d *Driver) controllerReady() error { return d.inputErr }

func (d *Driver) releaseControllerPointer(ctx context.Context, _ controllerRequest) error {
	return d.sendKeyboardInput(keyboardInput{VK: 1, Flags: keyUp})
}

func (d *Driver) controllerEmergencyRelease() controllerEmergencyRelease {
	// Captured before workers start: never read Driver fields concurrently
	// with a blocked capture or a pending close.
	input := d.input
	return func(ctx context.Context, keys []string, pointer *controllerRequest, text bool) error {
		if input == nil {
			return fmt.Errorf("Interception input is not connected")
		}
		var failures []error
		if text {
			failures = append(failures, input.releaseKeys())
		}
		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return errors.Join(append(failures, err)...)
			}
			vk, err := KeyCode(key)
			if err == nil {
				var in keyboardInput
				in, err = keyboardScanCode(vk)
				if err == nil {
					in.Flags |= keyUp
					err = input.sendKey(in)
				}
			}
			failures = append(failures, err)
		}
		if pointer != nil {
			failures = append(failures, input.sendKey(keyboardInput{VK: 1, Flags: keyUp}))
		}
		return errors.Join(failures...)
	}
}
