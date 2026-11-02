package win32

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const maxTextBytes = 200

// A text stroke is a character key with any required Shift key before it.
// Preparation translates the entire string before sending any input.
type textStroke []keyboardInput

func validateText(text string) error {
	if len(text) == 0 || len(text) > maxTextBytes {
		return fmt.Errorf("text input needs 1..%d bytes", maxTextBytes)
	}
	for _, r := range text {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ' ') {
			return fmt.Errorf("Windows Interception text input supports Latin letters, digits and spaces; unsupported character %U", r)
		}
	}
	return nil
}

func (k keyboardController) typeText(ctx context.Context, text string, prepare func(string) ([]textStroke, error)) error {
	if err := validateText(text); err != nil {
		return err
	}
	if err := focusedInput(ctx, k.focus, func() error { return nil }); err != nil {
		return err
	}
	strokes, err := prepare(text)
	if err != nil {
		return err
	}
	for i, stroke := range strokes {
		if err := k.typeStroke(ctx, stroke); err != nil {
			return fmt.Errorf("text input at character %d (partial input possible): %w", i+1, err)
		}
	}
	return nil
}

func (k keyboardController) typeStroke(ctx context.Context, stroke textStroke) (err error) {
	var pressed []keyboardInput
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			key := pressed[i]
			key.Flags |= keyUp
			err = errors.Join(err, k.send(key))
		}
	}()
	for _, key := range stroke {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !k.foreground() {
			return fmt.Errorf("target window lost focus; stopped typing")
		}
		// A failed write may still have pressed a key; always attempt release.
		pressed = append(pressed, key)
		if err := k.send(key); err != nil {
			return err
		}
	}
	return waitKeyboardHold(ctx, 20*time.Millisecond, k.foreground)
}
