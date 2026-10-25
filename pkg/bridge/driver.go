package bridge

import (
	"context"
	"fmt"
	"image"
	"math"
	"time"
)

type TextBlock struct {
	Text       string  `json:"text"`
	Confidence float64 `json:"confidence"`
	X          int     `json:"x"`
	Y          int     `json:"y"`
	W          int     `json:"w"`
	H          int     `json:"h"`
}
type OCRRecognizer interface {
	RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []TextBlock, error)
}
type TargetDriver interface {
	Name() string
	Connect(context.Context) error
	Screencap(context.Context) (image.Image, []byte, error)
	RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []TextBlock, error)
	Tap(context.Context, int, int) error
	Swipe(context.Context, int, int, int, int, int) error
	KeyTap(context.Context, string) error
	KeyHold(context.Context, string, int) error
	MouseMoveRel(context.Context, int, int) error
	Close() error
}
type TextInput interface {
	InputText(context.Context, string) error
}

// InputEvent is one captured human input, timed from the start of a recording.
// Kind is "down" or "up" with a Key name the drivers accept (W, SPACE, LMB),
// "move" with a relative mouse delta, or "wheel" with DY in notches.
type InputEvent struct {
	At   time.Duration `json:"at"`
	Kind string        `json:"kind"`
	Key  string        `json:"key,omitempty"`
	DX   int           `json:"dx,omitempty"`
	DY   int           `json:"dy,omitempty"`
}
type KeyToggle interface {
	KeyDown(context.Context, string) error
	KeyUp(context.Context, string) error
}

func Wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
func PixelRect(img image.Image, r [4]float64) (image.Rectangle, error) {
	b := img.Bounds()
	for _, v := range r {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return image.Rectangle{}, fmt.Errorf("invalid ROI")
		}
	}
	norm := true
	for _, v := range r {
		if v > 1 {
			norm = false
		}
	}
	if norm {
		r[0] *= float64(b.Dx())
		r[2] *= float64(b.Dx())
		r[1] *= float64(b.Dy())
		r[3] *= float64(b.Dy())
	}
	rect := image.Rect(b.Min.X+int(r[0]), b.Min.Y+int(r[1]), b.Min.X+int(r[0]+r[2]), b.Min.Y+int(r[1]+r[3])).Intersect(b)
	if rect.Empty() {
		return rect, fmt.Errorf("ROI is outside screenshot")
	}
	return rect, nil
}

type NoOCR struct{}

func (NoOCR) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []TextBlock, error) {
	return "", nil, fmt.Errorf("OCR unavailable: configure an LLM endpoint or install MaaFramework with OCR resources")
}
