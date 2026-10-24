package maa

import (
	"context"
	"image"
	"image/draw"
	"os"
	"strings"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// The elevated Windows helper supplies images, so Maa OCR must work with no
// controller bound. Ordinary CGO-free tests still need no native libraries.
func TestInstalledRuntimeOCROnly(t *testing.T) {
	path, resource := os.Getenv("ALICELOOP_MAA_TEST_LIB"), os.Getenv("ALICELOOP_MAA_TEST_RESOURCE")
	if path == "" || resource == "" {
		t.Skip("set ALICELOOP_MAA_TEST_LIB and ALICELOOP_MAA_TEST_RESOURCE for native OCR")
	}
	l, err := openLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := loadAPI(l)
	if err != nil {
		t.Fatal(err)
	}
	d := &Driver{a: a, lib: l, res: a.MaaResourceCreate()}
	defer d.Close()
	ctx := context.Background()
	if err = d.wait(ctx, d.res, a.MaaResourcePostBundle(d.res, resource), a.MaaResourceStatus); err != nil {
		t.Fatal(err)
	}
	d.task = a.MaaTaskerCreate()
	if d.task == 0 || a.MaaTaskerBindResource(d.task, d.res) == 0 {
		t.Fatal("OCR resource binding failed")
	}
	small := image.NewRGBA(image.Rect(0, 0, 130, 30))
	draw.Draw(small, small.Bounds(), image.White, image.Point{}, draw.Src)
	drawer := font.Drawer{Dst: small, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(5, 20)}
	drawer.DrawString("HELLO 123")
	frame := image.NewRGBA(image.Rect(0, 0, 800, 300))
	for y := 0; y < 120; y++ {
		for x := 0; x < 520; x++ {
			frame.Set(x+100, y+80, small.At(x/4, y/4))
		}
	}
	text, boxes, err := d.RecognizeROI(ctx, frame, [4]float64{100, 80, 520, 120}, "ocr_text")
	if err != nil || !strings.Contains(text, "123") || len(boxes) == 0 {
		t.Fatalf("controller-free OCR: %q, %v, %v", text, boxes, err)
	}
	for _, box := range boxes {
		if box.X < 100 || box.Y < 80 || box.X+box.W > 620 || box.Y+box.H > 200 {
			t.Fatalf("cropped OCR box lost frame coordinates: %+v", box)
		}
	}
	text, _, err = d.RecognizeROI(ctx, frame, [4]float64{0, 0, 80, 60}, "ocr_text")
	if err != nil || strings.TrimSpace(text) != "" {
		t.Fatalf("empty ROI should not be a recognition error: %q %v", text, err)
	}
}
