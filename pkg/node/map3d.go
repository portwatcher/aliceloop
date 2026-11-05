package node

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"

	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

// The 3D route map localizer and target (docs/video-route.md §5, §6): the
// local model service localizes each frame in a map reconstructed from a
// walkthrough video, and the leg follows the map's reference route. The map
// itself stays on the machine (~/.aliceloop/maps/<map>); a recipe names it
// and carries only the game's HUD boxes and field of view.
const (
	LocalizerMap3D = "map3d"
	TargetMapRoute = "map_route"
)

// Map3DSpec is the map3d localizer's block.
//
//	{"map": "clione-v2", "hud": [[0, 0, 0.2, 0.05]], "hfov_deg": 74.8}
type Map3DSpec struct {
	Map string `json:"map"`
	// HUD lists [x, y, w, h] boxes as fractions of the frame whose
	// keypoints the service ignores.
	HUD [][4]float64 `json:"hud,omitempty"`
	// HFOVDeg is the game camera's horizontal field of view (0: the map
	// camera's); Width and MaxKeypoints override the service's defaults.
	HFOVDeg      float64 `json:"hfov_deg,omitempty"`
	Width        int     `json:"width,omitempty"`
	MaxKeypoints int     `json:"max_keypoints,omitempty"`
}

func (s Map3DSpec) Validate() error {
	if !map3d.MapName.MatchString(s.Map) {
		return fmt.Errorf("%s map3d needs a map name (a directory under ~/.aliceloop/maps)", Navigate)
	}
	for _, b := range s.HUD {
		if b[0] < 0 || b[1] < 0 || b[2] <= 0 || b[3] <= 0 || b[0]+b[2] > 1 || b[1]+b[3] > 1 {
			return fmt.Errorf("%s map3d HUD box %v is not inside the frame as fractions", Navigate, b)
		}
	}
	if s.HFOVDeg != 0 && (s.HFOVDeg < 20 || s.HFOVDeg > 150) || s.Width < 0 || s.Width > 4096 || s.MaxKeypoints < 0 || s.MaxKeypoints > 8192 {
		return fmt.Errorf("%s map3d needs hfov_deg 20–150, width 0–4096 and max_keypoints 0–8192", Navigate)
	}
	return nil
}

// Config is the service configuration of the spec.
func (s Map3DSpec) Config() map3d.Config {
	return map3d.Config{HUD: s.HUD, HFOVDeg: s.HFOVDeg, Width: s.Width, MaxKeypoints: s.MaxKeypoints}
}

// Map3DLocator localizes one frame in a 3D route map.
type Map3DLocator interface {
	Locate(ctx context.Context, img image.Image) (map3d.Fix, error)
}

// Map3DIO is what a map3d leg needs from the controller besides LegIO: a
// configured locator for the map, and the map's reference route.
type Map3DIO interface {
	Map3D(ctx context.Context, s Map3DSpec) (Map3DLocator, error)
	MapRoute(name string) ([]map3d.RoutePose, error)
}

// The map's frame has +Y up, -Z along the route and +X to its right; the
// leg's tracker works in a plane (X, Y) with Z up and measures headings
// counterclockwise from +X. So map (x, y, z) is leg (x, -z, y): seen from
// above the plane is the map's, and a right turn lowers the heading, which
// the localization's chirality of -1 makes "positive turns right".

// MapPoint converts a map position to the leg's coordinates.
func MapPoint(p [3]float64) nav.Point { return nav.Point{X: p[0], Y: -p[2], Z: p[1]} }

// MapHeading is the leg heading and the pitch of a camera forward axis in
// the map's frame, in degrees.
func MapHeading(f []float64) (heading, pitch float64) {
	heading = math.Atan2(-f[2], f[0]) * 180 / math.Pi
	pitch = math.Asin(math.Max(-1, math.Min(1, f[1]))) * 180 / math.Pi
	return heading, pitch
}

// MapRoute samples the map's reference route between the target's From and
// To (source video seconds; To 0 is the end) every Spacing map units, the
// last pose always included, as a route in the leg's coordinates.
func MapRoute(name string, poses []map3d.RoutePose, t TargetSpec) (Route, error) {
	spacing := t.Spacing
	if spacing == 0 {
		spacing = DefaultMapSpacing
	}
	var sel []map3d.RoutePose
	for _, p := range poses {
		if p.T >= t.From && (t.To == 0 || p.T <= t.To) {
			sel = append(sel, p)
		}
	}
	if len(sel) == 0 {
		return Route{}, fmt.Errorf("map %s has no route between %.1f and %.1f s", name, t.From, t.To)
	}
	r := Route{ID: name + "_route", Units: "map"}
	add := func(p map3d.RoutePose) {
		pt := MapPoint(p.Position)
		r.Waypoints = append(r.Waypoints, RouteWaypoint{ID: "t" + strconv.FormatFloat(p.T, 'f', 1, 64), X: pt.X, Y: pt.Y, Z: pt.Z})
	}
	walked, last := 0.0, sel[0]
	for i, p := range sel {
		if i == 0 {
			continue
		}
		walked += nav.Distance(MapPoint(last.Position), MapPoint(p.Position))
		last = p
		if walked >= spacing && i < len(sel)-1 {
			add(p)
			walked = 0
		}
	}
	add(sel[len(sel)-1])
	return r, nil
}

// DefaultMapSpacing is the distance between sampled waypoints in map units
// (a map spans about 100).
const DefaultMapSpacing = 4.0

// map3dLocalizer adapts the service to the leg's Localizer: only a located
// fix moves the leg; uncertain and lost are ErrNoFix, so no input follows.
type map3dLocalizer struct {
	ctx     context.Context
	locator Map3DLocator
	name    string
}

func (l *map3dLocalizer) Name() string { return LocalizerMap3D }

func (l *map3dLocalizer) Locate(f nav.Frame) (nav.Fix, bool, error) {
	if f.Image == nil {
		return nav.Fix{}, false, fmt.Errorf("%w: no frame", nav.ErrNoFix)
	}
	fix, err := l.locator.Locate(l.ctx, f.Image)
	if err != nil {
		return nav.Fix{}, false, err
	}
	if !fix.Located() || len(fix.Forward) != 3 {
		return nav.Fix{}, false, fmt.Errorf("%w: map %s %s (%s, %d inliers)", nav.ErrNoFix, l.name, fix.State, fix.Mode, fix.Inliers)
	}
	heading, pitch := MapHeading(fix.Forward)
	return nav.Fix{Position: MapPoint([3]float64{fix.Position[0], fix.Position[1], fix.Position[2]}), Heading: heading, HeadingKnown: true,
		Pitch: pitch, PitchKnown: true, Absolute: true}, true, nil
}

func map3dLocalization(ctx context.Context, s Map3DSpec, io LegIO) (legLocalization, error) {
	m, ok := io.(Map3DIO)
	if !ok {
		return legLocalization{}, errors.New(Navigate + " map3d: this controller has no model service for 3D route maps")
	}
	loc, err := m.Map3D(ctx, s)
	if err != nil {
		return legLocalization{}, err
	}
	return legLocalization{localizer: &map3dLocalizer{ctx: ctx, locator: loc, name: s.Map}, units: "map", chirality: -1}, nil
}
