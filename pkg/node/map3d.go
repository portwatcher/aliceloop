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
	// CameraArm is the game camera's distance to the character, in map
	// units. When set, the leg follows the character, not the camera: a
	// third-person camera swings around the character as it turns, so near
	// a waypoint steering by the camera's position turns the wrong way. The
	// live character is the camera centre plus CameraArm along the view, and
	// the waypoints are the video character's positions (the map's
	// loc/characters.json). 0 follows the camera.
	CameraArm float64 `json:"camera_arm,omitempty"`
	// MapBuild, when set, is the build of the map the leg was written for
	// (map.json's build, which tools/routemap's follow stage copies here):
	// a leg run on another build of the map fails before it moves, since
	// its blind stretches, events and route seconds came from that build.
	MapBuild string `json:"map_build,omitempty"`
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
	if s.HFOVDeg != 0 && (s.HFOVDeg < 20 || s.HFOVDeg > 150) || s.Width < 0 || s.Width > 4096 || s.MaxKeypoints < 0 || s.MaxKeypoints > 8192 || s.CameraArm < 0 || s.CameraArm > 50 {
		return fmt.Errorf("%s map3d needs hfov_deg 20–150, width 0–4096, max_keypoints 0–8192 and camera_arm 0–50", Navigate)
	}
	if s.MapBuild != "" && !map3d.BuildID.MatchString(s.MapBuild) {
		return fmt.Errorf("%s map3d map_build %q is not a map's build id (8–64 lowercase hex digits)", Navigate, s.MapBuild)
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
//
// With character, the waypoints are the video character's positions and
// keyframes without one are left out.
func MapRoute(name string, poses []map3d.RoutePose, t TargetSpec, character bool) (Route, error) {
	spacing := t.Spacing
	if spacing == 0 {
		spacing = DefaultMapSpacing
	}
	var sel []map3d.RoutePose
	for _, p := range poses {
		if p.T >= t.From && (t.To == 0 || p.T <= t.To) && (!character || p.HasCharacter) {
			if character {
				p.Position = p.Character
			}
			sel = append(sel, p)
		}
	}
	if len(sel) == 0 && character {
		return Route{}, fmt.Errorf("map %s has no character positions between %.1f and %.1f s: build the map with an actor box under [masks] (docs/routemap.md), or set camera_arm 0", name, t.From, t.To)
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

// alongRoute projects p onto the polyline through the waypoints: s is the
// position as a fractional waypoint index (2.5 is halfway from the third
// waypoint to the fourth), off the distance from the path.
func alongRoute(w []RouteWaypoint, p nav.Point) (s, off float64) {
	off = nav.Distance(p, wpPoint(w[0]))
	for i := 0; i+1 < len(w); i++ {
		a, b := wpPoint(w[i]), wpPoint(w[i+1])
		ab := nav.Point{X: b.X - a.X, Y: b.Y - a.Y, Z: b.Z - a.Z}
		l := ab.X*ab.X + ab.Y*ab.Y + ab.Z*ab.Z
		u := 0.0
		if l > 0 {
			u = math.Max(0, math.Min(1, ((p.X-a.X)*ab.X+(p.Y-a.Y)*ab.Y+(p.Z-a.Z)*ab.Z)/l))
		}
		q := nav.Point{X: a.X + u*ab.X, Y: a.Y + u*ab.Y, Z: a.Z + u*ab.Z}
		if d := nav.Distance(p, q); d < off {
			s, off = float64(i)+u, d
		}
	}
	return s, off
}

// aheadOf is the waypoint to head for at route position s: the next one
// once the actor is a quarter of the way past one, never one behind index.
func aheadOf(s float64, index, n int) int {
	next := int(math.Ceil(s - 0.25))
	return max(index, min(next, n-1))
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
	// arm moves the fix from the camera to the character along the view.
	arm float64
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
	var at [3]float64
	for i := range at {
		at[i] = fix.Position[i] + l.arm*fix.Forward[i]
	}
	return nav.Fix{Position: MapPoint(at), Heading: heading, HeadingKnown: true,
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
	return legLocalization{localizer: &map3dLocalizer{ctx: ctx, locator: loc, name: s.Map, arm: s.CameraArm}, units: "map", chirality: -1}, nil
}

// aimAhead points the view's yaw and pitch errors at the first waypoint at
// least l from the actor (the last one when none is), keeping its distance
// and arrival on the next waypoint.
func aimAhead(v *nav.View, t *nav.Tracker, ahead []RouteWaypoint, l float64, planar bool) {
	goal := wpPoint(ahead[len(ahead)-1])
	for _, w := range ahead {
		if p := wpPoint(w); nav.Distance(t.Position, p) >= l {
			goal = p
			break
		}
	}
	if planar {
		goal.Z = 0
	}
	if t.HeadingKnown {
		v.AngleError = nav.BearingError(t.Position, t.Heading, t.Chirality, goal)
	}
	if t.PitchKnown {
		up := math.Atan2(goal.Z-t.Position.Z, math.Hypot(goal.X-t.Position.X, goal.Y-t.Position.Y)) * 180 / math.Pi
		v.Pitch = up - t.Pitch
		v.Status.PitchErrorDeg = v.Pitch
	}
}

func wpPoint(w RouteWaypoint) nav.Point { return nav.Point{X: w.X, Y: w.Y, Z: w.Z} }
