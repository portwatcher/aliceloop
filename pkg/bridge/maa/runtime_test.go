package maa

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Optional real-ABI integration; ordinary tests and builds require no Maa runtime.
func TestInstalledRuntimeCapture(t *testing.T) {
	path := os.Getenv("ALICELOOP_MAA_TEST_LIB")
	if path == "" {
		t.Skip("set ALICELOOP_MAA_TEST_LIB to exercise a real MaaFramework release")
	}
	l, e := openLibrary(path)
	if e != nil {
		t.Fatal(e)
	}
	a, e := loadAPI(l)
	if e != nil {
		l.close()
		t.Fatal(e)
	}
	var create func(string) uintptr
	if e = l.bind("MaaReplayControllerCreate", &create); e != nil {
		l.close()
		t.Fatal(e)
	}
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 80, 60))
	img.Set(12, 8, color.RGBA{R: 250, G: 70, B: 20, A: 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	os.WriteFile(filepath.Join(dir, "frame.png"), b.Bytes(), 0600)
	record := "{\"type\":\"connect\",\"timestamp\":0,\"success\":true,\"cost\":0,\"version\":\"5\",\"uuid\":\"test\",\"width\":80,\"height\":60}\n" +
		"{\"type\":\"screencap\",\"timestamp\":1,\"success\":true,\"cost\":0,\"path\":\"frame.png\"}\n"
	if e = os.WriteFile(filepath.Join(dir, "record.jsonl"), []byte(record), 0600); e != nil {
		t.Fatal(e)
	}
	d := &Driver{a: a, lib: l, ctrl: create(filepath.Join(dir, "record.jsonl"))}
	defer d.Close()
	if d.ctrl == 0 {
		t.Fatal("replay controller creation failed")
	}
	ctx := context.Background()
	if e = d.wait(ctx, d.ctrl, a.MaaControllerPostConnection(d.ctrl), a.MaaControllerStatus); e != nil {
		t.Fatal(e)
	}
	raw := uint8(1)
	if a.MaaControllerSetOption(d.ctrl, 3, unsafe.Pointer(&raw), 1) == 0 {
		t.Fatal("raw screenshot option failed")
	}
	captured, data, e := d.Screencap(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if len(data) == 0 || captured.Bounds() != image.Rect(0, 0, 80, 60) {
		t.Fatal("empty native capture")
	}
	t.Log("loaded", a.MaaVersion(), "captured", captured.Bounds())
	if resource := os.Getenv("ALICELOOP_MAA_TEST_RESOURCE"); resource != "" {
		d.res = a.MaaResourceCreate()
		if e = d.wait(ctx, d.res, a.MaaResourcePostBundle(d.res, resource), a.MaaResourceStatus); e != nil {
			t.Fatal(e)
		}
		d.task = a.MaaTaskerCreate()
		if a.MaaTaskerBindResource(d.task, d.res) == 0 || a.MaaTaskerBindController(d.task, d.ctrl) == 0 {
			t.Fatal("tasker bind failed")
		}
		small := image.NewRGBA(image.Rect(0, 0, 130, 30))
		draw.Draw(small, small.Bounds(), image.White, image.Point{}, draw.Src)
		drawer := font.Drawer{Dst: small, Src: image.Black, Face: basicfont.Face7x13, Dot: fixed.P(5, 20)}
		drawer.DrawString("HELLO 123")
		large := image.NewRGBA(image.Rect(0, 0, 520, 120))
		for y := 0; y < 120; y++ {
			for x := 0; x < 520; x++ {
				large.Set(x, y, small.At(x/4, y/4))
			}
		}
		text, _, err := d.RecognizeROI(ctx, large, [4]float64{0, 0, 1, 1}, "ocr_text")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "123") {
			t.Fatalf("native OCR did not read fixture: %q", text)
		}
		t.Log("OCR:", text)
	}

}

func TestMissingRuntimeFallsBack(t *testing.T) {
	warned := false
	d := &Driver{LibraryPath: filepath.Join(t.TempDir(), "missing-library"), Fallback: sim.New(nil, 4), Warning: func(string) { warned = true }}
	if e := d.Connect(context.Background()); e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	img, _, e := d.Screencap(context.Background())
	if e != nil || img == nil || !warned || !strings.Contains(d.Name(), "sim") {
		t.Fatalf("native fallback failed: %v", e)
	}
}
