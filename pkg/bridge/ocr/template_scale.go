package ocr

import (
	"image"
	"image/color"

	xdraw "golang.org/x/image/draw"
)

// ResizeTemplate resamples template colors and support together. Opaque
// assets retain Catmull-Rom scaling. For a masked asset, bilinear interpolation
// retains only fully supported pixels and restores their opaque color; a
// partially covered edge is unknown background, not a dark template pixel.
// An empty result remains transparent and is rejected by the matcher.
func ResizeTemplate(tmpl image.Image, size image.Point) image.Image {
	b := tmpl.Bounds()
	transparent := false
	for y := b.Min.Y; y < b.Max.Y && !transparent; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := tmpl.At(x, y).RGBA(); a < 0xffff {
				transparent = true
				break
			}
		}
	}
	dst := image.NewRGBA(image.Rectangle{Max: size})
	if !transparent {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), tmpl, b, xdraw.Src, nil)
		return dst
	}
	// Binary support follows the same convention as rotatedPlane. Colors are
	// converted to opaque before interpolation; transparency describes where
	// the template is known, not how to composite it onto an unknown scene.
	masked := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			c := color.NRGBAModel.Convert(tmpl.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if c.A >= 128 {
				c.A = 255
				masked.SetNRGBA(x, y, c)
			}
		}
	}
	xdraw.BiLinear.Scale(dst, dst.Bounds(), masked, masked.Bounds(), xdraw.Src, nil)
	for y := 0; y < size.Y; y++ {
		for x := 0; x < size.X; x++ {
			c := dst.RGBAAt(x, y)
			if c.A != 255 {
				dst.SetRGBA(x, y, color.RGBA{})
			}
		}
	}
	return dst
}
