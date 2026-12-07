package maaext

import (
	"context"
	"image"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// TestWorkbenchScalesToTheClientSize opens a workbench on a window twice
// the recipe's client size, as a cook derived from a 1280x720 recipe met a
// 1920x1080 window on 2026-12-08: captures keep the window's size until
// Load names a client size, then come out at it (OpenWorkbench's raw-size
// mode is turned off again, which a target alone does not do), a wheel
// point of the client maps back onto the window, and a Load without a size
// returns to raw captures.
func TestWorkbenchScalesToTheClientSize(t *testing.T) {
	rt := testRuntime(t, IdleLogDir())
	menu := sim.GenshinMenu()
	menu.Scale = 2
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	w, err := OpenWorkbench(WorkbenchOptions{Runtime: rt, Custom: &DriverController{Driver: menu, Ctx: ctx}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	size := func() image.Point {
		t.Helper()
		img, err := w.Capture()
		if err != nil {
			t.Fatal(err)
		}
		return img.Bounds().Size()
	}
	if got := size(); got != image.Pt(1280, 720) {
		t.Fatalf("capture before a client size: %v, want the window's 1280x720", got)
	}
	if err := w.Load("", node.Catalog{}, nil, []int{640, 360}); err != nil {
		t.Fatal(err)
	}
	if got := size(); got != image.Pt(640, 360) {
		t.Fatalf("capture after Load with a 640x360 client: %v", got)
	}
	if got := w.windowPoint(100, 50); got != image.Pt(200, 100) {
		t.Fatalf("wheel point of client (100,50) on the window: %v, want (200,100)", got)
	}
	if err := w.Load("", node.Catalog{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := size(); got != image.Pt(1280, 720) {
		t.Fatalf("capture after Load without a client size: %v, want 1280x720", got)
	}
	if got := w.windowPoint(100, 50); got != image.Pt(100, 50) {
		t.Fatalf("wheel point without a client size: %v, want it unchanged", got)
	}
}
