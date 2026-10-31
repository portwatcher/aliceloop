package node

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// MinimapSpec is the minimap localizer: a north-up minimap (the map fixed,
// the player pointer rotating) registered on a pre-baked world map with
// Maa's FeatureMatch on every observation. Pixel values are recipe client
// pixels; fixes come out in the coordinates of the map frame, so the route,
// arrival_radius, stuck_threshold and max_speed are in the frame's units.
//
//	{"center": [1480, 190], "radius": 90, "arrow": 14, "frame": "world",
//	 "scale": 2.4, "heading": {"name": "facing", "node": "Read.Facing", "kind": "number"}}
type MinimapSpec struct {
	// Center and Radius are the minimap circle. Arrow is the radius around
	// the centre the player pointer covers; it and everything outside the
	// circle are masked out of the match.
	Center [2]int `json:"center"`
	Radius int    `json:"radius"`
	Arrow  int    `json:"arrow"`
	// Frame names the map_frame attachment. Its image is the world_map the
	// minimap is matched on and its coordinates are the fixes' coordinates;
	// the route must be drawn in the same frame.
	Frame string `json:"frame"`
	// Scale is world-map pixels per minimap pixel: the side of the box the
	// masked minimap matches on the world map divided by its diameter. A
	// match whose box is more than 20% off that size is rejected.
	Scale float64 `json:"scale"`
	// Block is the side, in world-map pixels, of the window searched around
	// the previous fix (default twice the minimap's footprint on the map);
	// a miss there, and every frame while lost, searches the whole map. The
	// cost of a fix grows with the area searched.
	Block int `json:"block,omitempty"`
	// MinInliers is the least number of matched keypoints a fix needs
	// (default 20, at least 4).
	MinInliers int `json:"min_inliers,omitempty"`
	// Detector is FeatureMatch's keypoint detector: SIFT (default), KAZE,
	// AKAZE, BRISK or ORB.
	Detector string `json:"detector,omitempty"`
	// Heading optionally names a number reading of the facing in degrees
	// clockwise from up (map north), such as an AliceHeading node on the
	// pointer; it becomes the fix's heading, so no probe walk is needed.
	// Without it, or on a frame it misses, the tracker measures the heading
	// from the displacement after a forward move.
	Heading *Reading `json:"heading,omitempty"`
}

const defaultMinInliers = 20

// FeatureDetectors are the detectors Maa's FeatureMatch offers without an
// OpenCV build that has xfeatures2d.
var FeatureDetectors = []string{"SIFT", "KAZE", "AKAZE", "BRISK", "ORB"}

func (s MinimapSpec) Validate() error {
	if s.Center[0] < 0 || s.Center[1] < 0 || s.Radius < 8 || s.Radius > 1024 || s.Arrow < 0 || s.Arrow >= s.Radius {
		return fmt.Errorf("minimap needs a centre at nonnegative pixels, a radius of 8–1024 and an arrow radius of 0 to below the radius")
	}
	if !validName(s.Frame) {
		return fmt.Errorf("minimap needs a map_frame attachment id")
	}
	if math.IsNaN(s.Scale) || !(s.Scale > 0) || s.Scale > 100 {
		return fmt.Errorf("minimap scale must be world-map pixels per minimap pixel, above 0 and at most 100")
	}
	if foot := s.Footprint(); s.Block != 0 && (float64(s.Block) < math.Ceil(foot) || s.Block > 32768) {
		return fmt.Errorf("minimap block must be 0 (default) or %d–32768 world-map pixels: the minimap's footprint must fit", int(math.Ceil(foot)))
	}
	if s.MinInliers != 0 && (s.MinInliers < 4 || s.MinInliers > 1000) {
		return fmt.Errorf("minimap min_inliers must be 0 (default %d) or 4–1000", defaultMinInliers)
	}
	if s.Detector != "" && !slices.Contains(FeatureDetectors, s.Detector) {
		return fmt.Errorf("minimap detector %q is not one of %s", s.Detector, strings.Join(FeatureDetectors, ", "))
	}
	if s.Heading != nil {
		if s.Heading.Kind != KindNumber {
			return fmt.Errorf("minimap heading must be a number reading")
		}
		if _, err := validateReadings([]Reading{*s.Heading}); err != nil {
			return fmt.Errorf("minimap heading: %w", err)
		}
	}
	return nil
}

// Footprint is the side of the minimap's square on the world map.
func (s MinimapSpec) Footprint() float64 { return 2 * float64(s.Radius) * s.Scale }

// Circle is the square around the minimap circle in client pixels.
func (s MinimapSpec) Circle() image.Rectangle {
	c := image.Pt(s.Center[0], s.Center[1])
	return image.Rectangle{Min: c.Sub(image.Pt(s.Radius, s.Radius)), Max: c.Add(image.Pt(s.Radius, s.Radius))}
}

func (s MinimapSpec) block() int {
	if s.Block > 0 {
		return s.Block
	}
	return int(math.Ceil(2 * s.Footprint()))
}

func (s MinimapSpec) minInliers() int {
	if s.MinInliers > 0 {
		return s.MinInliers
	}
	return defaultMinInliers
}

func (s MinimapSpec) detector() string {
	if s.Detector != "" {
		return s.Detector
	}
	return FeatureDetectors[0]
}

// NewMinimap is the localizer a leg runs for s on world, matching through
// matcher(detector, min_inliers) with the defaults applied; the cook's
// minimap probe builds the same one. A zero scale accepts a box of any
// size and searches the whole map, which is how a probe measures it.
func (s MinimapSpec) NewMinimap(world image.Image, matcher func(detector string, minInliers int) nav.FeatureMatcher) *nav.Minimap {
	return &nav.Minimap{Center: image.Pt(s.Center[0], s.Center[1]), Radius: s.Radius, Arrow: s.Arrow, Map: world,
		Scale: s.Scale, Block: s.block(), MinInliers: s.minInliers(), Matcher: matcher(s.detector(), s.minInliers())}
}

// MapIO is what a map-registered localizer needs besides LegIO: the
// recipe's map frames and decoded world maps, and a feature matcher. The
// Maa adapter implements it with FeatureMatch; RunLeg refuses a minimap leg
// whose io lacks it.
type MapIO interface {
	MapFrame(id string) (MapFrame, error)
	WorldMap(id string) (image.Image, error)
	// FeatureMatcher matches with the named detector and asks for at least
	// minInliers keypoints. Pure green template pixels must be ignored.
	FeatureMatcher(detector string, minInliers int) nav.FeatureMatcher
}

// minimapLocalizer reports nav.Minimap's world-map fixes in the frame's
// coordinates, with the heading reading as the fix's heading when it reads.
type minimapLocalizer struct {
	minimap *nav.Minimap
	frame   MapFrame
	heading string
}

func (l *minimapLocalizer) Name() string { return LocalizerMinimap }

func (l *minimapLocalizer) Locate(f nav.Frame) (nav.Fix, bool, error) {
	fix, ok, err := l.minimap.Locate(f)
	if err != nil || !ok {
		return nav.Fix{}, false, err
	}
	x, y := l.frame.Coordinate(fix.Position.X, fix.Position.Y)
	fix.Position = nav.Point{X: x, Y: y}
	if l.heading != "" {
		if deg, ok := degrees(f.Readings[l.heading]); ok {
			fix.Heading, fix.HeadingKnown = l.frame.Heading(deg), true
		}
	}
	return fix, true, nil
}

// degrees parses a heading reading; a blank or malformed one is unknown, so
// the tracker falls back to the displacement probe.
func degrees(text string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

// minimapLocalization builds the minimap localizer for a leg over route.
func minimapLocalization(s MinimapSpec, route Route, io LegIO) (legLocalization, error) {
	if route.Frame != s.Frame {
		return legLocalization{}, fmt.Errorf("%s minimap localizes in map frame %s, but route %s is in %q", Navigate, s.Frame, route.ID, route.Frame)
	}
	maps, ok := io.(MapIO)
	if !ok {
		return legLocalization{}, fmt.Errorf("%s minimap: this controller supplies no world map or feature matcher", Navigate)
	}
	frame, err := maps.MapFrame(s.Frame)
	if err != nil {
		return legLocalization{}, err
	}
	if err := frame.Validate(); err != nil {
		return legLocalization{}, err
	}
	world, err := maps.WorldMap(frame.Image)
	if err != nil {
		return legLocalization{}, fmt.Errorf("world map %s: %w", frame.Image, err)
	}
	if world == nil || world.Bounds().Empty() {
		return legLocalization{}, fmt.Errorf("world map %s is empty", frame.Image)
	}
	l := &minimapLocalizer{frame: frame, minimap: s.NewMinimap(world, maps.FeatureMatcher)}
	out := legLocalization{localizer: l, units: frame.Units, planar: true, chirality: 1}
	// A north-up map is seen from above, where turning right (the mouse to
	// the right) is clockwise: that raises the angle of a y-down frame and
	// lowers that of a y-up one. The tracker still flips the sign when a
	// turn says otherwise.
	if frame.YAxis == "up" {
		out.chirality = -1
	}
	if s.Heading != nil {
		l.heading = s.Heading.Name
		out.readings = []Reading{*s.Heading}
	}
	return out, nil
}
