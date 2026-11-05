// Package nav is AliceLoop's navigation loop, split into four interfaces a
// recipe chooses implementations of:
//
//   - a Localizer says where the actor is and which way it faces (HUD
//     coordinates, the player marker on the game's full map);
//   - a TargetSource says where the goal is (waypoints, a POI on the same map
//     frame, a tracked marker drawn on the HUD);
//   - a Steering model turns the remaining error into input (ground walking
//     with mouse yaw, or free six-degree-of-freedom flight);
//   - a progress signal tells movement from a stall (displacement from the
//     localizer, or a shrinking distance readout).
//
// The per-game data is templates, ROIs and key bindings. Nothing here is a
// recorded route: every step is chosen from the current observation.
package nav

import (
	"image"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/bridge"
)

// Frame is one observation the navigation loop reads: the captured image,
// the recipe's ROI readings on it, and the boxes each ROI found.
type Frame struct {
	Image    image.Image
	Readings map[string]string
	Blocks   map[string][]bridge.TextBlock
}

// Fix is where a localizer placed the actor on one frame.
type Fix struct {
	Position Point
	// Heading is set when the frame shows the facing directly (a view cone,
	// a rotated marker, a minimap arrow); otherwise the tracker derives it
	// from the displacement after a forward move.
	Heading      float64
	HeadingKnown bool
	// Pitch is the camera's pitch in degrees above the horizon, when the
	// localizer measures it (a 3D map pose).
	Pitch      float64
	PitchKnown bool
	// Absolute fixes, such as HUD coordinates, persist from frame to frame
	// and pass the plausible-speed filter. Map fixes are only meaningful
	// relative to a target found on the same frame.
	Absolute bool
}

// Localizer reports the actor's position, and the heading when visible.
type Localizer interface {
	Name() string
	Locate(Frame) (Fix, bool, error)
}

// Goal is where a target source found the goal.
type Goal struct {
	ID string
	// Position is in the localizer's space (a waypoint, a map POI).
	Position      Point
	PositionKnown bool
	// Camera-relative goals (HUD markers): degrees right of and above the
	// screen center, whether the marker sat on the screen edge (direction
	// only), and the distance readout.
	Bearing, Pitch float64
	BearingKnown   bool
	Clamped        bool
	Distance       float64
	DistanceKnown  bool
}

// TargetSource reports the goal on a frame, given the actor's fix if any.
type TargetSource interface {
	Name() string
	Locate(Frame, *Fix) (Goal, bool, error)
}

// Status is the navigation summary published with the world state.
type Status struct {
	Localizer      string  `json:"localizer"`
	Target         string  `json:"target"`
	Steering       string  `json:"steering"`
	TargetID       string  `json:"target_id,omitempty"`
	Units          string  `json:"units"`
	Arrived        bool    `json:"arrived"`
	BearingKnown   bool    `json:"bearing_known"`
	PitchErrorDeg  float64 `json:"pitch_error_deg,omitempty"`
	YawPxPerDegree float64 `json:"yaw_px_per_degree,omitempty"`
	Fixes          int     `json:"fixes"`
}

// View is what a navigation leg concluded after one observation; the leg
// stores it and the steering model acts on it.
type View struct {
	Status        Status
	Position      Point
	PositionKnown bool
	Heading       float64
	HeadingKnown  bool
	Chirality     float64
	Waypoint      *Waypoint
	Remaining     int
	Distance      float64
	DistanceKnown bool
	ArrivalRadius float64
	Elevation     float64
	// AngleError is the signed yaw error in degrees; positive turns right.
	AngleError float64
	// Pitch is the pitch error in degrees, positive to look up: the marker's
	// height on screen (HUD markers), or the goal's elevation angle less the
	// camera's pitch when PitchKnown (a 3D map pose).
	Pitch      float64
	PitchKnown bool
	// CameraPitch is the camera's own pitch when PitchKnown.
	CameraPitch float64
	Clamped     bool
	Stuck       bool
	Noisy       bool
}

func Distance(a, b Point) float64 {
	return math.Sqrt((a.X-b.X)*(a.X-b.X) + (a.Y-b.Y)*(a.Y-b.Y) + (a.Z-b.Z)*(a.Z-b.Z))
}

func NormalizeDegrees(v float64) float64 {
	v = math.Mod(v+180, 360)
	if v < 0 {
		v += 360
	}
	return v - 180
}

// DifferentialHeading is the direction of a displacement, when the
// displacement is long enough to mean one.
func DifferentialHeading(a, b Point) (float64, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	if math.Hypot(dx, dy) < .15 {
		return 0, false
	}
	return math.Atan2(dy, dx) * 180 / math.Pi, true
}

// BearingError is the signed yaw from heading to the target; chirality maps
// the localizer's angle convention to "positive turns right".
func BearingError(p Point, heading, chirality float64, target Point) float64 {
	return NormalizeDegrees(math.Atan2(target.Y-p.Y, target.X-p.X)*180/math.Pi-heading) * chirality
}

// Translates reports whether a steering command moves the actor, so the
// next fix measures displacement and heading. Turns walk after rotating.
func Translates(id string) bool {
	switch id {
	case "move_forward_probe", "turn_left", "turn_right", "thrust_forward", "spiral_search_nav", "swim_forward",
		"move_forward_hold", "swim_forward_hold":
		return true
	}
	return false
}

var number = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

func firstNumber(text string) (float64, bool) {
	m := number.FindString(strings.ReplaceAll(text, "−", "-"))
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(m, 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func center(b bridge.TextBlock) Point {
	return Point{X: float64(b.X) + float64(b.W)/2, Y: float64(b.Y) + float64(b.H)/2}
}
