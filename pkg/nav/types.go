package nav

// Localizer, target and steering kinds a navigation status reports.
const (
	LocalizerHUDCoords = "hud_coords"
	TargetMapPOI       = "map_poi"
	TargetHUDMarker    = "hud_marker"
	SteeringGround     = "ground"
	SteeringFree6DOF   = "free_6dof"
	// SteeringCamera3D moves where the camera looks (swimming, flying) and
	// needs a localizer that measures the camera's pitch.
	SteeringCamera3D = "camera3d"
	// SteeringFollow repeats a 3D route map's walkthrough by the author's
	// views (pkg/follow) instead of aiming at waypoints.
	SteeringFollow = "follow"
)

// Point is a position in a localizer's units.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// Waypoint is a named position.
type Waypoint struct {
	ID string  `json:"id"`
	X  float64 `json:"x"`
	Y  float64 `json:"y"`
	Z  float64 `json:"z"`
}

func (w Waypoint) Point() Point { return Point{w.X, w.Y, w.Z} }

// Step is one input primitive of a command: key_hold and wait last
// DurationMS, key_tap repeats Repeat times IntervalMS apart, and
// mouse_move_rel moves the camera by DX, DY.
type Step struct {
	Action     string `json:"action"`
	Key        string `json:"key,omitempty"`
	DX         int    `json:"dx,omitempty"`
	DY         int    `json:"dy,omitempty"`
	Repeat     int    `json:"repeat,omitempty"`
	DurationMS int    `json:"duration_ms,omitempty"`
	IntervalMS int    `json:"interval_ms,omitempty"`
}

// Choice is one candidate command: a steering macro, or a node AliceDecide
// ranks. Moves marks a command expected to displace the view.
type Choice struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Moves       bool   `json:"moves,omitempty"`
	Steps       []Step `json:"steps,omitempty"`
}

// Controls are the game's movement bindings and camera gains; zero fields
// take the defaults Effective fills in.
type Controls struct {
	Forward     string `json:"forward,omitempty"`
	Back        string `json:"back,omitempty"`
	StrafeLeft  string `json:"strafe_left,omitempty"`
	StrafeRight string `json:"strafe_right,omitempty"`
	Jump        string `json:"jump,omitempty"`
	RollLeft    string `json:"roll_left,omitempty"`
	RollRight   string `json:"roll_right,omitempty"`
	// YawPxPerDegree is relative mouse pixels per degree of camera yaw
	// (default 4); PitchPxPerDegree defaults to the yaw gain.
	YawPxPerDegree   float64 `json:"yaw_px_per_degree,omitempty"`
	PitchPxPerDegree float64 `json:"pitch_px_per_degree,omitempty"`
	InvertPitch      bool    `json:"invert_pitch,omitempty"`
	RollDegPerSecond float64 `json:"roll_deg_per_second,omitempty"`
	// ProbeMS is a heading probe and the walk after a turn (default 400);
	// WalkMS caps one advance toward the target (default 1500).
	ProbeMS int `json:"probe_ms,omitempty"`
	WalkMS  int `json:"walk_ms,omitempty"`
	// TurnToleranceDeg is the bearing error within which the actor advances
	// instead of turning (default 20).
	TurnToleranceDeg float64 `json:"turn_tolerance_deg,omitempty"`
	// LevelPitchDeg is the camera pitch ground steering keeps when the
	// localizer measures it (a 3D map pose): a level view localizes best.
	// Default -10 (a little below the horizon); a camera more than
	// LevelToleranceDeg (default 20) off it is levelled before walking.
	LevelPitchDeg     float64 `json:"level_pitch_deg,omitempty"`
	LevelToleranceDeg float64 `json:"level_tolerance_deg,omitempty"`
	// ContinuousForward keeps the forward key down across observations,
	// correcting the heading while moving, instead of one timed hold per
	// step (stop-and-go). The leg holds it on a lease: a turn, a frame
	// without a fix, a reflex and the end of the leg release it.
	ContinuousForward bool `json:"continuous_forward,omitempty"`
	// LookaheadUnits aims at the first waypoint at least this far ahead
	// instead of the next one (0: the next one). A waypoint closer than the
	// camera's arm swings across the view with every turn; arrival is still
	// judged on the next waypoint.
	LookaheadUnits float64 `json:"lookahead_units,omitempty"`
	// Descend and Ascend are the keys held together to swim down or up
	// (["CTRL", "F"]): with both set, camera3d keeps the camera near
	// LevelPitchDeg, where the view resembles the map's, and changes depth
	// with them while the waypoint is more than VerticalToleranceUnits
	// (default 1) below or above, instead of pitching the camera at it.
	Descend                []string `json:"descend,omitempty"`
	Ascend                 []string `json:"ascend,omitempty"`
	VerticalToleranceUnits float64  `json:"vertical_tolerance_units,omitempty"`
	// Sprint is the key held with forward to sprint (follow steering, on
	// straight stretches; empty: never). SprintS is how long a full
	// stamina lasts (default 4 s), SprintRestS how long an empty one takes
	// to refill (default 6 s).
	Sprint      string  `json:"sprint,omitempty"`
	SprintS     float64 `json:"sprint_s,omitempty"`
	SprintRestS float64 `json:"sprint_rest_s,omitempty"`
}

func (c Controls) Effective() Controls {
	if c.Forward == "" {
		c.Forward = "W"
	}
	if c.Back == "" {
		c.Back = "S"
	}
	if c.StrafeLeft == "" {
		c.StrafeLeft = "A"
	}
	if c.StrafeRight == "" {
		c.StrafeRight = "D"
	}
	if c.Jump == "" {
		c.Jump = "SPACE"
	}
	if c.YawPxPerDegree == 0 {
		c.YawPxPerDegree = 4
	}
	if c.PitchPxPerDegree == 0 {
		c.PitchPxPerDegree = c.YawPxPerDegree
	}
	if c.RollDegPerSecond == 0 {
		c.RollDegPerSecond = 90
	}
	if c.ProbeMS == 0 {
		c.ProbeMS = 400
	}
	if c.WalkMS == 0 {
		c.WalkMS = 1500
	}
	if c.TurnToleranceDeg == 0 {
		c.TurnToleranceDeg = 20
	}
	if c.LevelPitchDeg == 0 {
		c.LevelPitchDeg = -10
	}
	if c.LevelToleranceDeg == 0 {
		c.LevelToleranceDeg = 20
	}
	if c.VerticalToleranceUnits == 0 {
		c.VerticalToleranceUnits = 1
	}
	return c
}
