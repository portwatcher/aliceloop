package actuator

import (
	"context"
	"image"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// inputLog is a driver that records the inputs it receives.
type inputLog struct {
	calls []string
}

func (l *inputLog) Name() string                  { return "log" }
func (l *inputLog) Connect(context.Context) error { return nil }
func (l *inputLog) Close() error                  { return nil }
func (l *inputLog) Screencap(context.Context) (image.Image, []byte, error) {
	return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil, nil
}
func (l *inputLog) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return "", nil, nil
}
func (l *inputLog) Tap(_ context.Context, x, y int) error {
	l.calls = append(l.calls, "tap")
	return nil
}
func (l *inputLog) Swipe(context.Context, int, int, int, int, int) error {
	l.calls = append(l.calls, "swipe")
	return nil
}
func (l *inputLog) KeyTap(_ context.Context, k string) error {
	l.calls = append(l.calls, "tap "+k)
	return nil
}
func (l *inputLog) KeyHold(_ context.Context, k string, ms int) error {
	l.calls = append(l.calls, "hold "+k)
	return nil
}
func (l *inputLog) KeyDown(_ context.Context, k string) error {
	l.calls = append(l.calls, "down "+k)
	return nil
}
func (l *inputLog) KeyUp(_ context.Context, k string) error {
	l.calls = append(l.calls, "up "+k)
	return nil
}
func (l *inputLog) MouseMoveRel(context.Context, int, int) error {
	l.calls = append(l.calls, "move")
	return nil
}
