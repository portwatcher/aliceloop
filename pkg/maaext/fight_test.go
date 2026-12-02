package maaext

import (
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/fight"
)

func marker() *fight.Marker {
	return &fight.Marker{Boxes: [][4]int{{0, 0, 1280, 600}}, Min: 20, HFOVDeg: 90, AimY: 0.4,
		Color: fight.Color{Lo: [3]uint8{200, 0, 0}, Hi: [3]uint8{255, 60, 60}}}
}

// bar paints a mark of the marker's colour centred at x, y.
func bar(img *image.RGBA, x, y int) {
	for dy := -2; dy <= 2; dy++ {
		for dx := -20; dx <= 20; dx++ {
			img.Set(x+dx, y+dy, color.RGBA{230, 20, 20, 255})
		}
	}
}

// The target's mark becomes degrees off the screen's centre: at a
// quarter of a 90 degree view's width it is 26.6 degrees aside; above
// the line it is held at, the pitch is negative.
func TestMarkerBearing(t *testing.T) {
	eye := newMarkerEye(marker(), []int{1280, 720})
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	if _, _, ok := eye.bearing(img); ok {
		t.Fatal("a bearing on a frame without a mark")
	}
	bar(img, 960, 144)
	yaw, pitch, ok := eye.bearing(img)
	if !ok || math.Abs(yaw-26.57) > 0.3 || pitch >= 0 || math.Abs(pitch+12.7) > 0.5 {
		t.Fatalf("bearing %.2f %.2f %v, want about 26.6 right and 12.7 above the line", yaw, pitch, ok)
	}
	// another enemy's mark nearer the centre does not take the eye off
	// the one it follows
	bar(img, 700, 300)
	if yaw, _, ok := eye.bearing(img); !ok || math.Abs(yaw-26.57) > 0.3 {
		t.Fatalf("with a second mark the bearing is %.2f, want the followed mark's", yaw)
	}
	// a fresh eye takes the one nearest the centre
	if yaw, _, _ := newMarkerEye(marker(), []int{1280, 720}).bearing(img); yaw > 10 {
		t.Fatalf("a fresh eye looks %.2f aside, want the mark nearest the centre", yaw)
	}
	// a frame of another size scales the boxes
	small := image.NewRGBA(image.Rect(0, 0, 640, 360))
	bar(small, 480, 72)
	if yaw, _, ok := newMarkerEye(marker(), []int{1280, 720}).bearing(small); !ok || math.Abs(yaw-26.57) > 0.5 {
		t.Fatalf("on a half-size frame the bearing is %.2f %v", yaw, ok)
	}
}

// The Aion 2 recipe's marker holds the plate's bar as a live capture shows
// it, (240, 49, 76), and as the owner's compressed recording does,
// (253, 74, 82): a range from 50 green up missed every live frame and the
// camera followed nothing (2026-11-17).
func TestAionMarkerTakesTheLivePlateColour(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "aion2_main_quest", "recipe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Combat fight.Spec `json:"combat"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Combat.Marker == nil {
		t.Fatalf("no marker in the recipe's combat block: %v", err)
	}
	for _, c := range [][3]uint8{{240, 49, 76}, {253, 74, 82}} {
		img := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
		for dy := range 10 {
			for dx := range 142 {
				img.Set(900+dx, 610+dy, color.RGBA{c[0], c[1], c[2], 255})
			}
		}
		if _, _, ok := newMarkerEye(r.Combat.Marker, []int{2560, 1440}).bearing(img); !ok {
			t.Errorf("a plate's bar of %v is not found", c)
		}
	}
}

// Only a bar's shape is a mark: red text and red ground below the screen's
// middle drew the camera down to a view from above (live, 2026-11-17). The
// selected target's whole plate outweighs a hurt enemy's short bar.
func TestMarkerTakesOnlyABarsShape(t *testing.T) {
	m := marker()
	m.MaxHeight, m.MinFill = 14, 0.7
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	red := color.RGBA{230, 20, 20, 255}
	// ground and text, each of more pixels than the plate: tall, sparse
	for y := 400; y < 440; y += 2 {
		for x := 300; x < 420; x += 2 {
			img.Set(x, y, red)
		}
	}
	for y := 150; y < 168; y++ {
		for x := 700; x < 760; x += 3 {
			img.Set(x, y, red)
		}
	}
	for x := 900; x < 912; x++ { // a hurt enemy's short bar
		for y := 200; y < 205; y++ {
			img.Set(x, y, red)
		}
	}
	bar(img, 960, 144) // the target's plate, 41x5
	yaw, _, ok := newMarkerEye(m, []int{1280, 720}).bearing(img)
	if !ok || math.Abs(yaw-26.57) > 0.3 {
		t.Fatalf("bearing %.2f %v, want the plate's 26.6", yaw, ok)
	}
}

// The machine's calibration replaces the block's camera gains.
func TestCalibrateFight(t *testing.T) {
	s := fight.Spec{Marker: marker(), Camera: fight.Camera{YawPxPerDeg: 5}}
	changed := calibrateFight(&s, calib.Profile{YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6, InvertPitch: true, HFOVDeg: 74.8})
	if s.Camera.YawPxPerDeg != 7.2 || s.Camera.PitchPxPerDeg != -13.6 || s.Marker.HFOVDeg != 74.8 {
		t.Fatalf("camera %+v marker %+v", s.Camera, s.Marker)
	}
	if got := strings.Join(changed, "; "); !strings.Contains(got, "yaw_px_per_degree 7.2") || !strings.Contains(got, "hfov_deg 74.8") || len(changed) != 3 {
		t.Fatalf("changed %q", got)
	}
	if marker().HFOVDeg != 90 || len(calibrateFight(&s, calib.Profile{})) != 0 {
		t.Fatal("an empty profile changed the block")
	}
}
