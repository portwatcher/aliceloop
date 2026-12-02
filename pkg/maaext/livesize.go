package maaext

import (
	"context"
	"fmt"
	"image"

	xdraw "golang.org/x/image/draw"
)

// liveFor is a marker leg's or a fight's input: the session's own driver
// when it has one, else Maa's controller. The driver captures the window
// at its own size, while the session has Maa scale every capture to the
// recipe's client size (SessionOptions.ClientSize) and the recipe's ROIs
// and templates are measured at that size; so the driver's frames are
// scaled the same way before any recipe node reads them. The size is that
// of one capture through Maa, taken here.
func (c *Components) liveFor(io *maaLeg) (LiveInput, error) {
	if c.Live == nil {
		return maaLive{io}, nil
	}
	ref, err := freshFrame(io.ctx)
	if err != nil {
		return nil, fmt.Errorf("the size Maa captures at: %w", err)
	}
	b := ref.Bounds()
	return scaledLive{LiveInput: c.Live, w: b.Dx(), h: b.Dy()}, nil
}

// scaledLive scales the captures of a LiveInput to w x h.
type scaledLive struct {
	LiveInput
	w, h int
}

func (s scaledLive) Capture(ctx context.Context) (image.Image, error) {
	img, err := s.LiveInput.Capture(ctx)
	if err != nil {
		return nil, err
	}
	return scaleFrame(img, s.w, s.h)
}

// scaleFrame scales img to w x h (as it is when it already has that
// size). A frame of another aspect ratio would distort what the recipe
// reads, so it is refused: the window was resized after the session
// checked it.
func scaleFrame(img image.Image, w, h int) (image.Image, error) {
	b := img.Bounds()
	if b.Dx() == w && b.Dy() == h {
		return img, nil
	}
	if d := b.Dx()*h - b.Dy()*w; b.Dx() <= 0 || b.Dy() <= 0 || abs(d) > b.Dx()*h/100 {
		return nil, fmt.Errorf("the window captures at %dx%d, another aspect ratio than the recipe's %dx%d: it was resized", b.Dx(), b.Dy(), w, h)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// bilinear between source pixels: at half size, the mean of each 2x2
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	return dst, nil
}
