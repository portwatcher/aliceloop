package node

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// Localizer, target and move-mode kinds. Kinds marked reserved validate as
// ErrNotImplemented: a recipe that needs them reports an engine gap instead
// of running a guessed substitute.
const (
	LocalizerHUDCoords = "hud_coords" // coordinates printed on the HUD (OCR)
	LocalizerMinimap   = "minimap"    // north-up minimap registered on a world map (FeatureMatch)
	LocalizerMapMarker = "map_marker" // reserved: player marker on the opened full map

	TargetRouteWaypoint = "route_waypoint" // absolute coordinates from a route attachment
	TargetMapPOI        = "map_poi"        // reserved: a POI on the opened full map
	TargetHUDMarker     = "hud_marker"     // a tracked marker on the live screen (MarkerSpec)

	MoveWalk = "walk"
)

// ErrNotImplemented names a declared capability this build cannot execute.
var ErrNotImplemented = errors.New("not implemented in this build")

// Route is a per-game coordinate route (BetterGI-style): ordered absolute
// waypoints with how to move there and what to do on arrival. It is data
// about the world, not recorded input: every step toward a waypoint is
// chosen from the current localization.
type Route struct {
	ID    string `json:"id"`
	Units string `json:"units,omitempty"` // e.g. "world" or "map_px"
	// Frame names the map_frame attachment the coordinates are in, when the
	// route is drawn on a world map; empty means the localizer's own units.
	Frame     string          `json:"frame,omitempty"`
	Waypoints []RouteWaypoint `json:"waypoints"`
}

// MapFrame relates a coordinate space to a world map image: image pixel =
// origin + coordinate × scale, with y growing down the image or up (north).
// A route and a map localizer that name the same frame share one space;
// imported routes (BetterGI-style) are converted into it.
type MapFrame struct {
	ID string `json:"id"`
	// Image is the world_map attachment the frame is drawn on.
	Image   string  `json:"image"`
	Units   string  `json:"units"`
	OriginX float64 `json:"origin_x"`
	OriginY float64 `json:"origin_y"`
	// Scale is image pixels per coordinate unit.
	Scale float64 `json:"scale"`
	YAxis string  `json:"y_axis"` // "down" or "up"
}

func (f MapFrame) Validate() error {
	if !validName(f.ID) || !validName(f.Image) || strings.TrimSpace(f.Units) == "" {
		return fmt.Errorf("map frame needs an id, a world_map image and units")
	}
	for _, v := range []float64{f.OriginX, f.OriginY, f.Scale} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("map frame %s has a nonfinite value", f.ID)
		}
	}
	if !(f.Scale > 0) || f.YAxis != "down" && f.YAxis != "up" {
		return fmt.Errorf("map frame %s needs a positive scale and y_axis down or up", f.ID)
	}
	return nil
}

// Pixel converts a coordinate to a world map image pixel.
func (f MapFrame) Pixel(x, y float64) (float64, float64) {
	if f.YAxis == "up" {
		y = -y
	}
	return f.OriginX + x*f.Scale, f.OriginY + y*f.Scale
}

// Coordinate converts a world map image pixel to a coordinate.
func (f MapFrame) Coordinate(px, py float64) (float64, float64) {
	x, y := (px-f.OriginX)/f.Scale, (py-f.OriginY)/f.Scale
	if f.YAxis == "up" {
		y = -y
	}
	return x, y
}

// Heading converts a facing on the north-up map, in degrees clockwise from
// up (AliceHeading's convention), to the frame's angle: atan2(Δy, Δx) of
// the facing in frame coordinates, the convention of the tracker's
// differential heading.
func (f MapFrame) Heading(clockwiseFromUp float64) float64 {
	if f.YAxis == "up" {
		return nav.NormalizeDegrees(90 - clockwiseFromUp)
	}
	return nav.NormalizeDegrees(clockwiseFromUp - 90)
}

// RouteWaypoint is one point of a route. Action names a pipeline node run
// on arrival (an interaction, a pickup); empty means pass through.
type RouteWaypoint struct {
	ID     string  `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Z      float64 `json:"z,omitempty"`
	Move   string  `json:"move,omitempty"`
	Action string  `json:"action,omitempty"`
}

func (r Route) Validate() error {
	if !validName(r.ID) || len(r.Waypoints) == 0 || len(r.Waypoints) > 4096 {
		return fmt.Errorf("route needs an id and 1–4096 waypoints")
	}
	seen := map[string]bool{}
	for _, w := range r.Waypoints {
		if !validName(w.ID) || seen[w.ID] {
			return fmt.Errorf("route %s: waypoint needs a unique id: %+v", r.ID, w)
		}
		seen[w.ID] = true
		for _, v := range []float64{w.X, w.Y, w.Z} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("route %s waypoint %s has a nonfinite coordinate", r.ID, w.ID)
			}
		}
		if w.Move != "" && w.Move != MoveWalk {
			return fmt.Errorf("route %s waypoint %s move %q: %w", r.ID, w.ID, w.Move, ErrNotImplemented)
		}
	}
	return nil
}

// NavigateParams is AliceNavigate: one closed-loop leg inside a single
// custom action. The pipeline is blocked while it runs, so the action polls
// the controller itself: capture, localize, locate the target, update
// progress and stuck state, run an in-flight reflex if one matches, steer,
// repeat. It succeeds on arrival at the last waypoint and fails, with the
// leg's evidence, on a cap or an unrecoverable observation.
//
//	{"localizer": {"kind": "hud_coords", "coords": {"name": "pos", "node": "Read.Coords", "kind": "text"}},
//	 "target": {"kind": "route_waypoint", "route": "verteron_chests"},
//	 "controls": {"forward": "W", "jump": "SPACE", "yaw_px_per_degree": 6},
//	 "arrival_radius": 4, "stuck_threshold": 0.6, "stuck_observations": 2,
//	 "reflexes": ["Popup.Close"], "max_steps": 200, "timeout_ms": 300000}
type NavigateParams struct {
	Localizer LocalizerSpec `json:"localizer"`
	Target    TargetSpec    `json:"target"`
	Steering  string        `json:"steering,omitempty"` // ground (default) | camera3d, follow (map3d only) | free_6dof (reserved)
	// Follow is follow steering's block (FollowSpec).
	Follow   *FollowSpec  `json:"follow,omitempty"`
	Controls nav.Controls `json:"controls,omitempty"`
	// ArrivalRadius, StuckThreshold and MaxSpeed are in the localizer's
	// units: the HUD's for hud_coords, the map frame's for minimap, the 3D
	// route map's for map3d (a map spans about 100).
	ArrivalRadius     float64 `json:"arrival_radius"`
	StuckThreshold    float64 `json:"stuck_threshold,omitempty"`
	StuckObservations int     `json:"stuck_observations,omitempty"`
	// MaxSpeed rejects implausible absolute fixes (units per second).
	MaxSpeed float64 `json:"max_speed,omitempty"`
	// Reflexes are pipeline nodes checked on every observation; the first
	// whose recognition hits runs as a sub-task (a popup close), then the leg
	// observes again.
	Reflexes []string `json:"reflexes,omitempty"`
	// MaxSteps (1–5000) and TimeoutMS (1–3600000) are mandatory caps (a
	// follow leg's steps are the frames it localizes);
	// ProgressTimeoutMS (optional) fails a leg whose best distance has not
	// improved by StuckThreshold for that long. MaxLost (1–5000, default
	// DefaultMaxLost) fails a leg after that many observations in a row
	// without a fix; a shorter run is skipped: a faded HUD, one misread line.
	MaxSteps          int `json:"max_steps"`
	TimeoutMS         int `json:"timeout_ms"`
	ProgressTimeoutMS int `json:"progress_timeout_ms,omitempty"`
	MaxLost           int `json:"max_lost,omitempty"`
	// CoastMS keeps keys held across frames without a fix for up to this
	// long after the last fix (0: release at once): a map3d leg passes a
	// stretch the map localizes poorly, such as the water's surface, on its
	// last heading. Then the lease ends as usual.
	CoastMS int `json:"coast_ms,omitempty"`
}

// DefaultMaxLost is how many observations in a row may have no fix.
const DefaultMaxLost = 30

func (p NavigateParams) lostLimit() int {
	if p.MaxLost > 0 {
		return p.MaxLost
	}
	return DefaultMaxLost
}

// LocalizerSpec selects where-am-I. Coords is the hud_coords reading;
// Minimap is the minimap localizer's block.
type LocalizerSpec struct {
	Kind    string       `json:"kind"`
	Coords  *Reading     `json:"coords,omitempty"`
	Minimap *MinimapSpec `json:"minimap,omitempty"`
	Map3D   *Map3DSpec   `json:"map3d,omitempty"`
}

// TargetSpec selects where-is-the-goal. Route names a route attachment;
// Waypoints optionally restricts and orders it by id. map_route follows the
// map3d localizer's reference route from From to To (source video seconds,
// To 0 the end), sampled every Spacing map units (default 4).
type TargetSpec struct {
	Kind      string   `json:"kind"`
	Route     string   `json:"route,omitempty"`
	Waypoints []string `json:"waypoints,omitempty"`
	From      float64  `json:"from,omitempty"`
	To        float64  `json:"to,omitempty"`
	Spacing   float64  `json:"spacing,omitempty"`
	// MaxOffset is how far from the route's path a map_route leg may be,
	// in map units (default DefaultMaxOffset); farther ends the leg.
	MaxOffset float64 `json:"max_offset,omitempty"`
	// Marker is the hud_marker target's block.
	Marker *MarkerSpec `json:"marker,omitempty"`
}

// DefaultMaxOffset is a map_route leg's default max_offset.
const DefaultMaxOffset = 10.0

func (t TargetSpec) maxOffset() float64 {
	if t.MaxOffset > 0 {
		return t.MaxOffset
	}
	return DefaultMaxOffset
}

func (p NavigateParams) Validate() error {
	if p.Target.Kind == TargetHUDMarker {
		return p.validateMarker()
	}
	if p.Target.Marker != nil {
		return fmt.Errorf("%s has a marker block but target %q", Navigate, p.Target.Kind)
	}
	switch p.Localizer.Kind {
	case LocalizerHUDCoords:
		if p.Localizer.Coords == nil || p.Localizer.Coords.Kind != KindText || p.Localizer.Minimap != nil {
			return fmt.Errorf("%s hud_coords needs a text coords reading and no minimap block", Navigate)
		}
		if _, err := validateReadings([]Reading{*p.Localizer.Coords}); err != nil {
			return fmt.Errorf("%s: %w", Navigate, err)
		}
	case LocalizerMinimap:
		if p.Localizer.Minimap == nil || p.Localizer.Coords != nil {
			return fmt.Errorf("%s minimap needs a minimap block and no coords reading", Navigate)
		}
		if err := p.Localizer.Minimap.Validate(); err != nil {
			return fmt.Errorf("%s: %w", Navigate, err)
		}
	case LocalizerMap3D:
		if p.Localizer.Map3D == nil || p.Localizer.Coords != nil || p.Localizer.Minimap != nil {
			return fmt.Errorf("%s map3d needs a map3d block and no coords reading or minimap block", Navigate)
		}
		if err := p.Localizer.Map3D.Validate(); err != nil {
			return err
		}
	case LocalizerMapMarker:
		return fmt.Errorf("%s localizer %s: %w", Navigate, p.Localizer.Kind, ErrNotImplemented)
	default:
		return fmt.Errorf("%s has unknown localizer %q", Navigate, p.Localizer.Kind)
	}
	switch p.Target.Kind {
	case TargetRouteWaypoint:
		if !validName(p.Target.Route) {
			return fmt.Errorf("%s route_waypoint needs a route attachment id", Navigate)
		}
	case TargetMapRoute:
		t := p.Target
		if p.Localizer.Kind != LocalizerMap3D || t.Route != "" || len(t.Waypoints) > 0 {
			return fmt.Errorf("%s map_route follows the map3d localizer's map and takes no route attachment or waypoint ids", Navigate)
		}
		if t.From < 0 || t.To < 0 || t.To != 0 && t.To <= t.From || t.Spacing < 0 || t.Spacing > 50 || t.MaxOffset < 0 || t.MaxOffset > 100 || math.IsNaN(t.From+t.To+t.Spacing+t.MaxOffset) {
			return fmt.Errorf("%s map_route needs 0 <= from < to (to 0: the end), spacing 0–50 and max_offset 0–100", Navigate)
		}
	case TargetMapPOI:
		return fmt.Errorf("%s target %s: %w", Navigate, p.Target.Kind, ErrNotImplemented)
	default:
		return fmt.Errorf("%s has unknown target %q", Navigate, p.Target.Kind)
	}
	switch p.Steering {
	case "", nav.SteeringGround:
	case nav.SteeringCamera3D:
		if p.Localizer.Kind != LocalizerMap3D {
			return fmt.Errorf("%s camera3d steering needs the map3d localizer, which measures the camera's pitch", Navigate)
		}
	case nav.SteeringFollow:
		if err := p.validateFollow(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s steering %s: %w", Navigate, p.Steering, ErrNotImplemented)
	}
	if p.Follow != nil && p.Steering != nav.SteeringFollow {
		return fmt.Errorf("%s has a follow block but steering %q", Navigate, p.Steering)
	}
	if !(p.ArrivalRadius > 0) || p.StuckThreshold < 0 || p.StuckObservations < 0 || p.StuckObservations > 100 || p.MaxSpeed < 0 {
		return fmt.Errorf("%s needs a positive arrival radius and nonnegative stuck bounds", Navigate)
	}
	if p.MaxSteps < 1 || p.MaxSteps > 5000 || p.TimeoutMS < 1 || p.TimeoutMS > 3600000 || p.ProgressTimeoutMS < 0 || p.ProgressTimeoutMS > 3600000 {
		return fmt.Errorf("%s needs max_steps 1–5000, timeout_ms 1–3600000 and progress_timeout_ms 0–3600000", Navigate)
	}
	if p.CoastMS < 0 || p.CoastMS > 10000 {
		return fmt.Errorf("%s coast_ms must be 0–10000", Navigate)
	}
	if p.MaxLost < 0 || p.MaxLost > 5000 {
		return fmt.Errorf("%s max_lost must be 0 (default %d) to 5000", Navigate, DefaultMaxLost)
	}
	// A leg that gave up before its anchor's turn would never re-anchor.
	if m := p.Localizer.Minimap; m != nil && m.Anchor != nil && m.Anchor.afterLost() >= p.lostLimit() {
		return fmt.Errorf("%s minimap anchor after_lost %d must be below max_lost %d", Navigate, m.Anchor.afterLost(), p.lostLimit())
	}
	for _, r := range p.Reflexes {
		if strings.TrimSpace(r) == "" {
			return fmt.Errorf("%s reflex names must not be blank", Navigate)
		}
	}
	return nil
}

// Waypoints returns the route's waypoints the leg visits, in order.
func (p NavigateParams) Waypoints(r Route) ([]RouteWaypoint, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	if p.Target.Kind != TargetMapRoute && r.ID != p.Target.Route {
		return nil, fmt.Errorf("%s expects route %s, got %s", Navigate, p.Target.Route, r.ID)
	}
	if len(p.Target.Waypoints) == 0 {
		return r.Waypoints, nil
	}
	byID := map[string]RouteWaypoint{}
	for _, w := range r.Waypoints {
		byID[w.ID] = w
	}
	out := make([]RouteWaypoint, 0, len(p.Target.Waypoints))
	for _, id := range p.Target.Waypoints {
		w, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("%s: route %s has no waypoint %s", Navigate, r.ID, id)
		}
		out = append(out, w)
	}
	return out, nil
}
