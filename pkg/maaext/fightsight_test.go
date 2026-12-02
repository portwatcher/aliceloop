package maaext

import (
	"image"
	"math"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/sight"
)

func plateSpec() fight.Spec {
	return fight.Spec{Marker: marker(), Sight: &fight.Sight{Model: "plates", Foes: []string{"mob_plate"}}}
}

// The enemies' plates become the engine's foes: a quarter of a 90 degree
// view's width aside is 26.6 degrees, a plate 18 pixels tall on a 720
// pixel frame has size 0.025. Another class's box, and one outside the
// block's boxes, is no enemy.
func TestPlatesBecomeFoes(t *testing.T) {
	e := newPlateEye(plateSpec(), []int{1280, 720})
	boxes := []sight.Box{
		{Class: "mob_plate", Score: 0.9, X: 900, Y: 135, W: 120, H: 18},
		{Class: "other_plate", Score: 0.9, X: 600, Y: 300, W: 80, H: 18}, // an NPC, the player
		{Class: "mob_plate", Score: 0.8, X: 1100, Y: 650, W: 100, H: 18}, // below the marker's boxes: the HUD
	}
	foes, plates := e.see(boxes, 1280, 720)
	if len(foes) != 1 || len(plates) != 1 {
		t.Fatalf("foes %+v plates %v", foes, plates)
	}
	if math.Abs(foes[0].Yaw-26.57) > 0.3 || math.Abs(foes[0].Size-0.025) > 1e-9 {
		t.Fatalf("foe %+v", foes[0])
	}
	if plates[0] != image.Rect(900, 135, 1020, 153) {
		t.Fatalf("plate %v", plates[0])
	}
	// a frame of half the client's size: the boxes scale, the degrees stay
	half := []sight.Box{{Class: "mob_plate", X: 450, Y: 67, W: 60, H: 9}, {Class: "mob_plate", X: 550, Y: 325, W: 50, H: 9}}
	if foes, _ := e.see(half, 640, 360); len(foes) != 1 || math.Abs(foes[0].Yaw-26.57) > 0.5 {
		t.Fatalf("on a half-size frame: %+v", foes)
	}
	if newPlateEye(fight.Spec{Marker: marker()}, nil) != nil {
		t.Fatal("an eye without a sight block")
	}
	// without a marker the block's own field of view and boxes hold
	lone := newPlateEye(fight.Spec{Sight: &fight.Sight{Model: "m", Foes: []string{"mob_plate"}, HFOVDeg: 90}}, nil)
	if foes, _ := lone.see(boxes, 1280, 720); len(foes) != 2 {
		t.Fatalf("without boxes every plate of the class counts: %+v", foes)
	}
}

// With a detector, the target's mark is one under an enemy's plate. Red
// text low on the screen is the mark's colour and no plate is over it
// (live, 2026-11-17: the camera followed it down); the bar under the
// plate is the target even when the text is the larger patch.
func TestTheMarkIsOneUnderAPlate(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	bar(img, 960, 160) // the target's bar, under its plate
	bar(img, 400, 500) // red text
	bar(img, 400, 505) // more of it: the largest patch
	plates := []image.Rectangle{image.Rect(900, 135, 1020, 153)}
	blind := newMarkerEye(marker(), []int{1280, 720})
	if yaw, _, ok := blind.bearing(img); !ok || yaw > 0 {
		t.Fatalf("blind, the bearing is %.1f %v; the test's text is not the larger patch", yaw, ok)
	}
	eye := newMarkerEye(marker(), []int{1280, 720})
	yaw, _, ok := eye.bearingUnder(img, plates, true)
	if !ok || math.Abs(yaw-26.57) > 0.3 {
		t.Fatalf("with the plate the bearing is %.1f %v, want the bar's 26.6", yaw, ok)
	}
	// the detector misses the plate on a frame: the mark followed stays
	if yaw, _, ok := eye.bearingUnder(img, nil, true); !ok || math.Abs(yaw-26.57) > 0.3 {
		t.Fatalf("on a frame without the plate the bearing is %.1f %v", yaw, ok)
	}
	// no plate and nothing followed: the text is not a target
	if _, _, ok := newMarkerEye(marker(), []int{1280, 720}).bearingUnder(img, nil, true); ok {
		t.Fatal("a mark without a plate was taken for the target")
	}
	// a frame the detector could not look at is read as before
	if _, _, ok := newMarkerEye(marker(), []int{1280, 720}).bearingUnder(img, nil, false); !ok {
		t.Fatal("an ungated frame found no mark")
	}
}
