package nav

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// HUDMarker is the target source for games that draw the goal on the live
// screen: a marker located by a template, color signal or exact full-frame
// OCR label, with an optional distance readout. The marker's offset from
// the screen center converts to camera-relative bearing and pitch through
// the horizontal field of view; a marker pinned to the screen edge gives a
// direction only.
type HUDMarker struct {
	Marker     string
	MarkerText string
	Distance   string
	FOVDeg     float64
}

func (HUDMarker) Name() string { return recipe.TargetHUDMarker }

func (h HUDMarker) Locate(f Frame, _ *Fix) (Goal, bool, error) {
	g := Goal{ID: h.Marker}
	if v, ok := ReadoutDistance(f.Readings[h.Distance]); h.Distance != "" && ok {
		g.Distance, g.DistanceKnown = v, true
	}
	blocks := f.Blocks[h.Marker]
	if h.MarkerText != "" {
		var exact []bridge.TextBlock
		for _, b := range blocks {
			if strings.TrimSpace(b.Text) == strings.TrimSpace(h.MarkerText) {
				exact = append(exact, b)
			}
		}
		blocks = exact
		if len(blocks) == 0 {
			return Goal{}, false, fmt.Errorf("HUD text target %q is missing from the current frame", h.MarkerText)
		}
	}
	if len(blocks) > 1 {
		return Goal{}, false, fmt.Errorf("HUD marker requires exactly one current target; found %d", len(blocks))
	}
	if len(blocks) == 0 || f.Image == nil {
		if h.MarkerText != "" {
			return Goal{}, false, fmt.Errorf("HUD text target needs its current image")
		}
		return g, g.DistanceKnown, nil
	}
	b := f.Image.Bounds()
	if h.MarkerText != "" {
		box := blocks[0]
		// Check without adding unchecked integer dimensions. A clipped or
		// invalid OCR box cannot authorize steering toward an invented center.
		if b.Empty() || box.W <= 0 || box.H <= 0 || box.X < b.Min.X || box.Y < b.Min.Y || box.X >= b.Max.X || box.Y >= b.Max.Y || box.W > b.Max.X-box.X || box.H > b.Max.Y-box.Y {
			return Goal{}, false, fmt.Errorf("HUD text target has invalid current bounds")
		}
		g.ID = h.MarkerText
	}
	c := center(blocks[0])
	g.Bearing, g.Pitch = ScreenAngles(c.X-float64(b.Min.X), c.Y-float64(b.Min.Y), b.Dx(), b.Dy(), h.FOVDeg)
	g.BearingKnown = true
	const edge = 3
	box := blocks[0]
	g.Clamped = box.X-b.Min.X <= edge || box.Y-b.Min.Y <= edge || b.Max.X-(box.X+box.W) <= edge || b.Max.Y-(box.Y+box.H) <= edge
	return g, true, nil
}

var thousands = regexp.MustCompile(`(\d)[,\x{2009}\x{00a0}](\d{3})`)

// ReadoutDistance reads a distance label such as "250m", "1,234 m" or
// "1.2 km", in meters when a unit is shown, so the progress signal stays
// continuous when the game switches units.
func ReadoutDistance(text string) (float64, bool) {
	text = thousands.ReplaceAllString(text, "$1$2")
	v, ok := firstNumber(text)
	if ok && strings.Contains(strings.ToLower(text), "km") {
		v *= 1000
	}
	return v, ok
}

// ScreenAngles converts a screen point into degrees right of and above the
// view center for a pinhole camera with the given horizontal field of view
// (default 90°) and square pixels.
func ScreenAngles(x, y float64, w, h int, fovDeg float64) (float64, float64) {
	if fovDeg <= 0 {
		fovDeg = 90
	}
	focal := float64(w) / 2 / math.Tan(fovDeg*math.Pi/360)
	bearing := math.Atan((x-float64(w)/2)/focal) * 180 / math.Pi
	pitch := math.Atan((float64(h)/2-y)/focal) * 180 / math.Pi
	return bearing, pitch
}
