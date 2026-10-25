package loop

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	xdraw "golang.org/x/image/draw"
)

type focusObservation struct {
	selected string
	rows     []string
	keyBox   image.Rectangle
	rowBox   bridge.TextBlock
}

func (e *Engine) detectUIFocus(ctx context.Context, img image.Image, blocks []bridge.TextBlock, f recipe.UIFocus) (focusObservation, error) {
	boxes, err := ocr.KeyHintCandidates(ctx, img)
	if err != nil {
		return focusObservation{}, err
	}
	var valid []bridge.TextBlock
	bounds := img.Bounds()
	for _, b := range blocks {
		if b.W > 0 && b.H > 0 && b.X >= bounds.Min.X && b.Y >= bounds.Min.Y && b.X < bounds.Max.X && b.Y < bounds.Max.Y && b.W <= bounds.Max.X-b.X && b.H <= bounds.Max.Y-b.Y {
			valid = append(valid, b)
		}
	}
	var found []focusObservation
	attempts := 0
	for _, box := range boxes {
		rows := nav.KeyHintRows(valid, box)
		if len(rows) == 0 {
			continue
		}
		attempts++
		if attempts > 32 {
			return focusObservation{}, fmt.Errorf("too many text-associated key hints")
		}
		zoom, capOnZoom := isolateKeyHint(img, box)
		_, hints, err := e.Driver.RecognizeROI(ctx, zoom, [4]float64{0, 0, 1, 1}, "ocr_text")
		if err != nil {
			return focusObservation{}, err
		}
		if err := ctx.Err(); err != nil {
			return focusObservation{}, err
		}
		matches := 0
		for _, h := range hints {
			if strings.TrimSpace(h.Text) == f.KeyHint && h.Confidence >= .9 && h.Confidence <= 1 && glyphOnKeyCap(h, zoom.Bounds(), capOnZoom) {
				matches++
			}
		}
		if matches == 0 {
			continue
		}
		if matches != 1 || len(rows) != 1 {
			return focusObservation{}, fmt.Errorf("key hint or associated text row is ambiguous")
		}
		group, err := nav.UIFocusGroup(valid, rows[0], f.Target)
		if err != nil {
			return focusObservation{}, err
		}
		item := focusObservation{selected: strings.TrimSpace(rows[0].Text), keyBox: box, rowBox: rows[0]}
		for _, row := range group {
			item.rows = append(item.rows, strings.TrimSpace(row.Text))
		}
		found = append(found, item)
	}
	if len(found) != 1 {
		return focusObservation{}, fmt.Errorf("need one current %s key hint with a menu row; found %d", f.KeyHint, len(found))
	}
	return found[0], nil
}

// Keep every original pixel inside the detected cap. Replace only its external
// context with neutral padding: adjacent pointers or scenery must not become
// part of the OCR glyph. Neither the cap boundary nor its interior is trimmed.
func isolateKeyHint(img image.Image, box image.Rectangle) (*image.RGBA, image.Rectangle) {
	pad := max(2, box.Dy()/5)
	crop := box.Inset(-pad).Intersect(img.Bounds())
	clean := image.NewRGBA(crop)
	xdraw.Draw(clean, crop, &image.Uniform{color.White}, image.Point{}, xdraw.Src)
	xdraw.Draw(clean, box, img, box.Min, xdraw.Src)
	scale := math.Min(4, 512/float64(max(crop.Dx(), crop.Dy())))
	zoom := image.NewRGBA(image.Rect(0, 0, int(math.Round(float64(crop.Dx())*scale)), int(math.Round(float64(crop.Dy())*scale))))
	xdraw.CatmullRom.Scale(zoom, zoom.Bounds(), clean, crop, xdraw.Src, nil)
	zx, zy := float64(zoom.Bounds().Dx())/float64(crop.Dx()), float64(zoom.Bounds().Dy())/float64(crop.Dy())
	capOnZoom := image.Rect(int(math.Round(float64(box.Min.X-crop.Min.X)*zx)), int(math.Round(float64(box.Min.Y-crop.Min.Y)*zy)), int(math.Round(float64(box.Max.X-crop.Min.X)*zx)), int(math.Round(float64(box.Max.Y-crop.Min.Y)*zy)))
	return zoom, capOnZoom
}

// Padding helps OCR but cannot authorize a different nearby letter. Require
// a valid glyph box centered inside the detected cap with at least 75% of its
// area on the cap. All dimensions are from this frame's dynamically found box.
func glyphOnKeyCap(h bridge.TextBlock, bounds, cap image.Rectangle) bool {
	if h.W <= 0 || h.H <= 0 || h.X < bounds.Min.X || h.Y < bounds.Min.Y || h.X >= bounds.Max.X || h.Y >= bounds.Max.Y || h.W > bounds.Max.X-h.X || h.H > bounds.Max.Y-h.Y {
		return false
	}
	b := image.Rect(h.X, h.Y, h.X+h.W, h.Y+h.H)
	center := image.Pt(h.X+h.W/2, h.Y+h.H/2)
	intersect := b.Intersect(cap)
	return center.In(cap) && float64(intersect.Dx()*intersect.Dy()) >= .75*float64(h.W*h.H)
}
