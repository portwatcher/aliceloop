package loop

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/maa"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

type focusLocalOCR struct {
	bridge.TargetDriver // Input and capture deliberately have no implementation.
	local               *maa.LocalOCR
}

func (d focusLocalOCR) RecognizeROI(ctx context.Context, img image.Image, rect [4]float64, mode string) (string, []bridge.TextBlock, error) {
	return d.local.RecognizeROI(ctx, img, rect, mode)
}

// Optional native OCR validation uses only user-supplied saved frames. The
// ordinary test suite remains CGO-free and independent of a native runtime.
func TestUIFocusSavedFrames(t *testing.T) {
	path := os.Getenv("ALICELOOP_UI_FOCUS_FIXTURE")
	if path == "" {
		t.Skip("set ALICELOOP_UI_FOCUS_FIXTURE to local saved-frame cases")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Path, Target, Key, Selected string
	}
	if err := json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("invalid saved-frame cases: %v", err)
	}
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	local := &maa.LocalOCR{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := local.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer local.Close()
	e := Engine{Driver: focusLocalOCR{local: local}}
	for _, tc := range cases {
		file, err := os.Open(tc.Path)
		if err != nil {
			t.Fatal(err)
		}
		src, err := png.Decode(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, width := range []int{1200, 1600, 2000} {
			im := image.NewRGBA(image.Rect(0, 0, width, width*src.Bounds().Dy()/src.Bounds().Dx()))
			xdraw.CatmullRom.Scale(im, im.Bounds(), src, src.Bounds(), xdraw.Src, nil)
			_, blocks, err := local.RecognizeROI(ctx, im, [4]float64{0, 0, 1, 1}, "ocr_text")
			if err != nil {
				t.Fatal(err)
			}
			got, err := e.detectUIFocus(ctx, im, blocks, recipe.UIFocus{KeyHint: tc.Key, Target: tc.Target})
			if tc.Selected == "" && err == nil || tc.Selected != "" && (err != nil || got.selected != tc.Selected) {
				t.Errorf("source=%s width=%d got=%+v error=%v want=%s", tc.Path, width, got, err, tc.Selected)
			}
			t.Logf("source=%s width=%d selected=%s key_box=%v rows=%v error=%v", tc.Path, width, got.selected, got.keyBox, got.rows, err)
		}
	}
	testNativeFocusWrongGlyphs(t, ctx, &e)
}

func testNativeFocusWrongGlyphs(t *testing.T, ctx context.Context, e *Engine) {
	for _, label := range []string{"E", "P", "blank", "outside F"} {
		base := image.NewRGBA(image.Rect(0, 0, 640, 360))
		draw.Draw(base, base.Bounds(), &image.Uniform{color.Gray{Y: 90}}, image.Point{}, draw.Src)
		cap := image.Rect(200, 100, 234, 127)
		draw.Draw(base, cap, &image.Uniform{color.White}, image.Point{}, draw.Src)
		if label != "blank" {
			at, text := image.Pt(213, 120), label
			if label == "outside F" {
				at, text = image.Pt(234, 120), "F"
			}
			d := font.Drawer{Dst: base, Src: &image.Uniform{color.Black}, Face: basicfont.Face7x13, Dot: fixed.P(at.X, at.Y)}
			d.DrawString(text)
		}
		for _, scale := range []float64{.75, 1, 1.25} {
			im := image.NewRGBA(image.Rect(0, 0, int(640*scale), int(360*scale)))
			xdraw.CatmullRom.Scale(im, im.Bounds(), base, base.Bounds(), xdraw.Src, nil)
			blocks := []bridge.TextBlock{{Text: "Craft", Confidence: 1, X: int(280 * scale), Y: int(103 * scale), W: int(60 * scale), H: int(20 * scale)}}
			got, err := e.detectUIFocus(ctx, im, blocks, recipe.UIFocus{KeyHint: "F", Target: "Craft"})
			if err == nil {
				t.Errorf("native OCR authorized %s as F at scale %.2f: %+v", label, scale, got)
			}
			t.Logf("native negative glyph=%s scale=%.2f error=%v", label, scale, err)
		}
	}
}
