package win32

import "context"

// Focus acquisition may wait for the target. A cancellation during that wait
// must be observed before a new down event, cursor move, or camera input.
func focusedInput(ctx context.Context, focus, send func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := focus(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return send()
}
