package nav

import (
	"fmt"
	"image"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/ocr"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// MapMarker localizes from the player marker on the game's full map, in
// map pixels (y down, so heading 90 is south). The engine opens the map,
// recognizes the marker's template ROI on that frame, and closes it again.
// The heading comes from a rotated template match, from the view cone drawn
// at the marker, or, when the game shows neither, from the displacement
// after a forward probe.
type MapMarker struct {
	ROI     string
	Cone    *recipe.ViewCone
	Heading string
	// Scale converts the cone radii from reference pixels to frame pixels.
	Scale float64
}

func (MapMarker) Name() string { return recipe.LocalizerMapMarker }

func (m MapMarker) Locate(f Frame) (Fix, bool, error) {
	blocks := f.Blocks[m.ROI]
	if len(blocks) == 0 {
		return Fix{}, false, nil
	}
	fix := Fix{Position: center(blocks[0])}
	// Symmetric markers can locate reliably while their rotation is
	// ambiguous. Keep the position, but leave heading to the tracker probe.
	if m.Heading == recipe.MapHeadingDisplacement {
		return fix, true, nil
	}
	if deg, ok := RotationReading(f.Readings[m.ROI]); ok {
		fix.Heading, fix.HeadingKnown = NormalizeDegrees(deg-90), true
	}
	if m.Cone != nil && f.Image != nil {
		scale := m.Scale
		if scale <= 0 {
			scale = 1
		}
		inner := m.Cone.Inner
		if inner == 0 {
			inner = m.Cone.Radius / 4
		}
		at := image.Pt(int(fix.Position.X), int(fix.Position.Y))
		deg, n, err := ocr.ColorDirection(f.Image, at, int(float64(inner)*scale), int(float64(m.Cone.Radius)*scale+.5), m.Cone.Color, m.Cone.Tolerance)
		if err != nil {
			return Fix{}, false, err
		}
		if n >= 3 {
			fix.Heading, fix.HeadingKnown = deg, true
		}
	}
	return fix, true, nil
}

// RotationReading extracts the matched orientation from a rotated template
// reading ("match 0.951 at 120,80 rot 45"): degrees clockwise from up.
func RotationReading(text string) (float64, bool) {
	i := strings.Index(text, " rot ")
	if i < 0 {
		return 0, false
	}
	return firstNumber(text[i+5:])
}

// HeadingFromRotation converts a rotated-template reading, such as a
// north-up minimap arrow, into a heading in the map-pixel convention.
func HeadingFromRotation(text string) (float64, bool) {
	deg, ok := RotationReading(text)
	if !ok {
		return 0, false
	}
	return NormalizeDegrees(deg - 90), true
}

// MapPOI finds the goal on the same map frame as the player marker: a
// template ROI (an icon such as a crafting bench), or a map label read by an
// OCR ROI.
type MapPOI struct {
	ROI  string
	Text string
}

func (MapPOI) Name() string { return recipe.TargetMapPOI }

func (m MapPOI) Locate(f Frame, _ *Fix) (Goal, bool, error) {
	blocks := f.Blocks[m.ROI]
	if m.Text == "" {
		if len(blocks) == 0 {
			return Goal{}, false, nil
		}
		return Goal{ID: m.ROI, Position: center(blocks[0]), PositionKnown: true}, true, nil
	}
	b, ok := BestLabel(blocks, m.Text)
	if !ok {
		return Goal{}, false, nil
	}
	return Goal{ID: m.Text, Position: center(b), PositionKnown: true}, true, nil
}

// BestLabel picks the block whose text is the label: an exact match first,
// then the shortest block containing it, then the highest confidence. A
// header "圣遗物" and a button "圣遗物推荐" are different labels.
func BestLabel(blocks []bridge.TextBlock, label string) (bridge.TextBlock, bool) {
	want := normalizeLabel(label)
	if want == "" {
		return bridge.TextBlock{}, false
	}
	var best bridge.TextBlock
	bestLen, found := 0, false
	for _, b := range blocks {
		text := normalizeLabel(b.Text)
		if b.W <= 0 || b.H <= 0 || !strings.Contains(text, want) {
			continue
		}
		// Exact matches have the length of the label, so the shortest
		// containing block wins; confidence breaks ties.
		n := len(text)
		if !found || n < bestLen || (n == bestLen && b.Confidence > best.Confidence) {
			best, bestLen, found = b, n, true
		}
	}
	return best, found
}

func normalizeLabel(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

// LocateMap recognizes a map frame into a fix relative to the goal: the
// player's map position minus the POI's, so the map's pan between openings
// cancels out and the goal sits at the origin.
func LocateMap(loc Localizer, target TargetSource, f Frame) (Fix, Goal, error) {
	fix, ok, err := loc.Locate(f)
	if err != nil {
		return Fix{}, Goal{}, err
	}
	if !ok {
		return Fix{}, Goal{}, fmt.Errorf("player marker not found on the map")
	}
	goal, ok, err := target.Locate(f, &fix)
	if err != nil {
		return Fix{}, Goal{}, err
	}
	if !ok {
		return Fix{}, Goal{}, fmt.Errorf("target not found on the map")
	}
	fix.Position = recipe.Point{X: fix.Position.X - goal.Position.X, Y: fix.Position.Y - goal.Position.Y}
	goal.Position = recipe.Point{}
	return fix, goal, nil
}
