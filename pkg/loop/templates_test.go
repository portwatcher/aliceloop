package loop

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func block(w, h int, box image.Rectangle) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{10, 10, 10, 255}}, image.Point{}, draw.Src)
	draw.Draw(img, box, &image.Uniform{color.RGBA{250, 250, 250, 255}}, image.Point{}, draw.Src)
	return img
}

func TestTemplatesRescaleToTheLiveWindow(t *testing.T) {
	// Calibrated at 400x200, the icon is a 40x20 block; the live window is
	// half the size, so the same icon is 20x10 at half the position.
	tmpl := block(40, 20, image.Rect(0, 0, 40, 20))
	frame := block(200, 100, image.Rect(30, 20, 50, 30))
	roi := recipe.ROI{Rect: [4]float64{0, 0, 1, 1}, Type: "template", Template: "icon.png"}
	r := &recipe.Recipe{Target: recipe.Target{ScreenWidth: 400, ScreenHeight: 200}, Perception: recipe.Perception{ROIs: map[string]recipe.ROI{"icon": roi}}}
	e := &Engine{Recipe: r}
	text, blocks, err := e.recognizeROI(context.Background(), frame, "icon", roi, map[string]image.Image{"icon": tmpl})
	if err != nil || !strings.HasPrefix(text, "match") || len(blocks) != 1 || blocks[0].X != 30 || blocks[0].Y != 20 || blocks[0].W != 20 || blocks[0].H != 10 {
		t.Fatalf("scaled match: text=%q blocks=%+v err=%v", text, blocks, err)
	}
	if len(e.templateCache) != 1 {
		t.Fatalf("scaled template not cached: %d", len(e.templateCache))
	}
	// Without a reference size the full-size template is used as is and the
	// half-size icon does not match it.
	plain := &Engine{Recipe: &recipe.Recipe{Perception: r.Perception}}
	if text, _, err := plain.recognizeROI(context.Background(), frame, "icon", roi, map[string]image.Image{"icon": tmpl}); err != nil || text != "" {
		t.Fatalf("unscaled template matched a half-size icon: %q %v", text, err)
	}
	// At the reference size nothing is rescaled.
	same := block(400, 200, image.Rect(60, 40, 100, 60))
	if text, _, err := e.recognizeROI(context.Background(), same, "icon", roi, map[string]image.Image{"icon": tmpl}); err != nil || !strings.HasPrefix(text, "match") || len(e.templateCache) != 1 {
		t.Fatalf("reference-size match: %q %v cache=%d", text, err, len(e.templateCache))
	}
}
