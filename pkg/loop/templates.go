package loop

import (
	"fmt"
	"image"
	"math"

	xdraw "golang.org/x/image/draw"
)

// scaledTemplate resizes a template captured at the recipe's reference size
// to the live frame, so a window that was resized since calibration still
// matches. Scaled copies are cached per frame size.
func (e *Engine) scaledTemplate(name string, tmpl image.Image, frame image.Rectangle) image.Image {
	if tmpl == nil || e.Recipe == nil {
		return tmpl
	}
	ref := image.Pt(e.Recipe.Target.ScreenWidth, e.Recipe.Target.ScreenHeight)
	if ref.X <= 0 || ref.Y <= 0 || (frame.Dx() == ref.X && frame.Dy() == ref.Y) {
		return tmpl
	}
	key := fmt.Sprintf("%s|%dx%d", name, frame.Dx(), frame.Dy())
	if cached, ok := e.templateCache[key]; ok {
		return cached
	}
	b := tmpl.Bounds()
	w := int(math.Round(float64(b.Dx()) * float64(frame.Dx()) / float64(ref.X)))
	h := int(math.Round(float64(b.Dy()) * float64(frame.Dy()) / float64(ref.Y)))
	if w < 1 || h < 1 {
		return tmpl
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), tmpl, b, xdraw.Src, nil)
	if e.templateCache == nil {
		e.templateCache = map[string]image.Image{}
	}
	e.templateCache[key] = dst
	return dst
}
