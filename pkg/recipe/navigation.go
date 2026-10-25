package recipe

import (
	"fmt"
	"strings"
)

// Navigation implementations a recipe can declare. The engine runs one loop
// over four interfaces: a localizer (where am I, which way am I facing), a
// target source (where is the goal), a steering model (which input closes the
// error), and a progress signal (is the distance shrinking). Per-game data is
// only templates, ROIs and key bindings.
const (
	LocalizerHUDCoords = "hud_coords"
	LocalizerMapMarker = "map_marker"
	LocalizerNone      = "none"

	TargetWaypoints = "waypoints"
	TargetMapPOI    = "map_poi"
	TargetHUDMarker = "hud_marker"

	SteeringGround   = "ground"
	SteeringFree6DOF = "free_6dof"

	MapHeadingTemplate     = "template"
	MapHeadingDisplacement = "displacement"
)

// MapView opens the game's full map at a reset zoom, where a template marks
// the player and the target is found on the same frame. Positions are map
// pixels relative to the target, so the map's pan between openings does not
// matter; the open macro must reset the zoom.
type MapView struct {
	Open []Step `yaml:"open" json:"open"`
	// Opened is the observed completion of Open; Close waits until Closed
	// matches, or by default until Opened no longer does.
	Opened    Condition  `yaml:"opened" json:"opened"`
	Close     []Step     `yaml:"close" json:"close"`
	Closed    *Condition `yaml:"closed,omitempty" json:"closed,omitempty"`
	TimeoutMS int        `yaml:"timeout_ms,omitempty" json:"timeout_ms,omitempty"`
	// Player names the template ROI of the player marker.
	Player string `yaml:"player" json:"player"`
	// Heading defaults to template: rotations provide heading, with a valid
	// cone taking precedence. Displacement ignores visual heading and learns
	// it from the position change after a forward probe; rotations still locate
	// the marker. It cannot be combined with Cone or Navigation.HeadingROI.
	Heading string `yaml:"heading,omitempty" json:"heading,omitempty"`
	// Cone reads the heading from the view cone some games draw at the marker.
	Cone *ViewCone `yaml:"cone,omitempty" json:"cone,omitempty"`
	// TargetOcclusion permits bounded registration back to a directly
	// observed target while the newly observed player marker covers it.
	TargetOcclusion *MapTargetOcclusion `yaml:"target_occlusion,omitempty" json:"target_occlusion,omitempty"`
}

// ViewCone is the colored wedge drawn in front of the player marker. Pixels
// of this color between Inner and Radius pixels (reference size) from the
// marker center give the facing direction.
type ViewCone struct {
	Color     string  `yaml:"color" json:"color"`
	Tolerance float64 `yaml:"tolerance,omitempty" json:"tolerance,omitempty"`
	Radius    int     `yaml:"radius" json:"radius"`
	Inner     int     `yaml:"inner,omitempty" json:"inner,omitempty"`
}

// HUDMarker is a tracked target drawn on the live screen, located by a
// template, color or unique color_component ROI, with an optional OCR distance readout.
type HUDMarker struct {
	Marker   string `yaml:"marker" json:"marker"`
	Distance string `yaml:"distance,omitempty" json:"distance,omitempty"`
	// FOVDeg is the horizontal field of view that converts screen offsets to
	// angles (default 90).
	FOVDeg float64 `yaml:"fov_deg,omitempty" json:"fov_deg,omitempty"`
}

// Controls are the key bindings and initial gains the steering models use
// when a recipe does not define its own movement choices. Gains are
// recalibrated from observed turns during the run.
type Controls struct {
	Forward     string `yaml:"forward,omitempty" json:"forward,omitempty"`
	Back        string `yaml:"back,omitempty" json:"back,omitempty"`
	StrafeLeft  string `yaml:"strafe_left,omitempty" json:"strafe_left,omitempty"`
	StrafeRight string `yaml:"strafe_right,omitempty" json:"strafe_right,omitempty"`
	Jump        string `yaml:"jump,omitempty" json:"jump,omitempty"`
	RollLeft    string `yaml:"roll_left,omitempty" json:"roll_left,omitempty"`
	RollRight   string `yaml:"roll_right,omitempty" json:"roll_right,omitempty"`
	// YawPxPerDegree is relative mouse pixels per degree of camera yaw
	// (default 4); PitchPxPerDegree defaults to the yaw gain.
	YawPxPerDegree   float64 `yaml:"yaw_px_per_degree,omitempty" json:"yaw_px_per_degree,omitempty"`
	PitchPxPerDegree float64 `yaml:"pitch_px_per_degree,omitempty" json:"pitch_px_per_degree,omitempty"`
	InvertPitch      bool    `yaml:"invert_pitch,omitempty" json:"invert_pitch,omitempty"`
	RollDegPerSecond float64 `yaml:"roll_deg_per_second,omitempty" json:"roll_deg_per_second,omitempty"`
	// ProbeMS is a heading probe and the walk after a turn (default 400);
	// WalkMS caps one advance toward the target (default 1500).
	ProbeMS int `yaml:"probe_ms,omitempty" json:"probe_ms,omitempty"`
	WalkMS  int `yaml:"walk_ms,omitempty" json:"walk_ms,omitempty"`
	// TurnToleranceDeg is the bearing error within which the actor advances
	// instead of turning (default 20).
	TurnToleranceDeg float64 `yaml:"turn_tolerance_deg,omitempty" json:"turn_tolerance_deg,omitempty"`
}

// NavigateGoal makes a stage a navigation leg: the engine steers toward the
// target until the stage's until is observed, or, without until, until the
// distance falls under the arrival radius.
type NavigateGoal struct {
	Target string `yaml:"target" json:"target"`
	// POI names a template ROI, or an ocr_text/screen_text ROI with Text,
	// located on the map frame (map_poi).
	POI  string `yaml:"poi,omitempty" json:"poi,omitempty"`
	Text string `yaml:"text,omitempty" json:"text,omitempty"`
	// ArrivalRadius and StuckThreshold override the navigation defaults in
	// this target's units (map pixels, readout units).
	ArrivalRadius  float64 `yaml:"arrival_radius,omitempty" json:"arrival_radius,omitempty"`
	StuckThreshold float64 `yaml:"stuck_threshold,omitempty" json:"stuck_threshold,omitempty"`
}

// EffectiveLocalizer resolves the declared localizer: hud_coords when an
// ocr_coords ROI exists, map_marker when a map view is declared, else none.
func (r Recipe) EffectiveLocalizer() string {
	if r.Navigation.Localizer != "" {
		return r.Navigation.Localizer
	}
	if r.Navigation.Map != nil {
		return LocalizerMapMarker
	}
	for _, roi := range r.Perception.ROIs {
		if roi.Type == "ocr_coords" {
			return LocalizerHUDCoords
		}
	}
	return LocalizerNone
}

// EffectiveSteering defaults to ground.
func (r Recipe) EffectiveSteering() string {
	if r.Navigation.Steering == "" {
		return SteeringGround
	}
	return r.Navigation.Steering
}

// Effective fills unset controls with conventional PC bindings and gains.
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
	return c
}

// MapOnlyROIs are matched on map frames only, never on every tick.
func (r Recipe) MapOnlyROIs() map[string]bool {
	out := map[string]bool{}
	if r.EffectiveLocalizer() != LocalizerMapMarker || r.Navigation.Map == nil {
		return out
	}
	out[r.Navigation.Map.Player] = true
	for _, s := range r.Stages {
		if s.Navigate != nil && s.Navigate.Target == TargetMapPOI {
			out[s.Navigate.POI] = true
		}
	}
	return out
}

func (r Recipe) validateNavigation() error {
	n := r.Navigation
	localizer := r.EffectiveLocalizer()
	switch localizer {
	case LocalizerHUDCoords, LocalizerMapMarker, LocalizerNone:
	default:
		return fmt.Errorf("navigation.localizer must be hud_coords, map_marker, or none")
	}
	steering := r.EffectiveSteering()
	if steering != SteeringGround && steering != SteeringFree6DOF {
		return fmt.Errorf("navigation.steering must be ground or free_6dof")
	}
	if len(n.Waypoints) > 0 && localizer != LocalizerHUDCoords {
		return fmt.Errorf("waypoints need the hud_coords localizer and an ocr_coords ROI")
	}
	if len(n.Waypoints) > 0 && steering == SteeringFree6DOF {
		return fmt.Errorf("free_6dof steering servos a hud_marker target, not waypoints")
	}
	if err := r.validateControls(); err != nil {
		return err
	}
	if localizer == LocalizerMapMarker {
		if err := r.validateMapView(); err != nil {
			return err
		}
	} else if n.Map != nil {
		return fmt.Errorf("navigation.map requires the map_marker localizer")
	}
	if h := n.HUDMarker; h != nil {
		roi, ok := r.Perception.ROIs[h.Marker]
		if !ok || (roi.Type != "template" && roi.Type != "color" && roi.Type != "color_component") {
			return fmt.Errorf("navigation.hud_marker.marker must name a template, color, or color_component ROI")
		}
		if h.Distance != "" {
			if roi, ok := r.Perception.ROIs[h.Distance]; !ok || (roi.Type != "ocr_number" && roi.Type != "ocr_text") {
				return fmt.Errorf("navigation.hud_marker.distance must name an ocr_number or ocr_text ROI")
			}
		}
		if !finite(h.FOVDeg) || h.FOVDeg < 0 || h.FOVDeg >= 180 {
			return fmt.Errorf("navigation.hud_marker.fov_deg must be below 180")
		}
	}
	if n.HeadingROI != "" {
		if roi, ok := r.Perception.ROIs[n.HeadingROI]; !ok || roi.Type != "template" || roi.Rotations < 4 {
			return fmt.Errorf("navigation.heading_roi must name a template ROI with at least 4 rotations")
		}
	}
	for _, s := range r.Stages {
		if err := r.validateNavigate(s, localizer, steering); err != nil {
			return fmt.Errorf("stage %s: %w", s.ID, err)
		}
	}
	return nil
}

func (r Recipe) validateControls() error {
	c := r.Navigation.Controls
	for _, v := range []float64{c.YawPxPerDegree, c.PitchPxPerDegree, c.RollDegPerSecond, c.TurnToleranceDeg} {
		if !finite(v) || v < 0 || v > 1000 {
			return fmt.Errorf("navigation.controls gains and tolerances must be 0–1000")
		}
	}
	if c.ProbeMS < 0 || c.ProbeMS > 10000 || c.WalkMS < 0 || c.WalkMS > 30000 {
		return fmt.Errorf("navigation.controls probe_ms must be 0–10000 and walk_ms 0–30000")
	}
	for _, key := range []string{c.Forward, c.Back, c.StrafeLeft, c.StrafeRight, c.Jump, c.RollLeft, c.RollRight} {
		if len(key) > 32 || strings.TrimSpace(key) != key {
			return fmt.Errorf("navigation.controls key %q is invalid", key)
		}
	}
	if (c.RollLeft == "") != (c.RollRight == "") {
		return fmt.Errorf("navigation.controls needs both roll_left and roll_right, or neither")
	}
	return nil
}

func (r Recipe) validateMapView() error {
	m := r.Navigation.Map
	if m == nil {
		return fmt.Errorf("the map_marker localizer needs navigation.map")
	}
	if err := r.validateMapTargetOcclusion(); err != nil {
		return err
	}
	if len(m.Open) == 0 || len(m.Close) == 0 || len(m.Open) > 16 || len(m.Close) > 16 {
		return fmt.Errorf("navigation.map needs 1–16 open and close steps")
	}
	for _, steps := range [][]Step{m.Open, m.Close} {
		for _, s := range steps {
			if s.Action == "wait_until" || s.Action == "tap_text" || s.Action == "tap_ocr_text" || s.Action == "tap_match" {
				return fmt.Errorf("navigation.map steps are inputs; completion is observed through opened and closed")
			}
			if err := s.Validate(); err != nil {
				return fmt.Errorf("navigation.map: %w", err)
			}
			if err := r.validateStepTarget(s); err != nil {
				return fmt.Errorf("navigation.map: %w", err)
			}
		}
	}
	if err := m.Opened.Validate(r.Perception.ROIs); err != nil {
		return fmt.Errorf("navigation.map.opened: %w", err)
	}
	if m.Closed != nil {
		if err := m.Closed.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("navigation.map.closed: %w", err)
		}
	}
	if m.TimeoutMS < 0 || m.TimeoutMS > 60000 {
		return fmt.Errorf("navigation.map.timeout_ms must be 0–60000")
	}
	if roi, ok := r.Perception.ROIs[m.Player]; !ok || roi.Type != "template" {
		return fmt.Errorf("navigation.map.player must name a template ROI")
	}
	switch m.Heading {
	case "", MapHeadingTemplate:
	case MapHeadingDisplacement:
		if m.Cone != nil || r.Navigation.HeadingROI != "" {
			return fmt.Errorf("navigation.map.heading displacement cannot be combined with cone or navigation.heading_roi")
		}
	default:
		return fmt.Errorf("navigation.map.heading must be template or displacement")
	}
	if c := m.Cone; c != nil {
		if !validColorSpec(c.Color) || !finite(c.Tolerance) || c.Tolerance < 0 || c.Tolerance > 1 {
			return fmt.Errorf("navigation.map.cone needs a #RRGGBB color and a tolerance in 0–1")
		}
		if c.Radius < 2 || c.Radius > 2000 || c.Inner < 0 || c.Inner >= c.Radius {
			return fmt.Errorf("navigation.map.cone needs radius 2–2000 and inner below radius")
		}
	}
	return nil
}

func (r Recipe) validateNavigate(s Stage, localizer, steering string) error {
	g := s.Navigate
	if g == nil {
		return nil
	}
	if s.UI != nil {
		return fmt.Errorf("a stage navigates or navigates the UI, not both")
	}
	if !finite(g.ArrivalRadius) || g.ArrivalRadius < 0 || !finite(g.StuckThreshold) || g.StuckThreshold < 0 {
		return fmt.Errorf("navigate arrival_radius and stuck_threshold cannot be negative")
	}
	switch g.Target {
	case TargetMapPOI:
		if localizer != LocalizerMapMarker {
			return fmt.Errorf("map_poi needs the map_marker localizer")
		}
		roi, ok := r.Perception.ROIs[g.POI]
		if !ok {
			return fmt.Errorf("navigate.poi must name a declared ROI")
		}
		switch roi.Type {
		case "template":
			if g.Text != "" {
				return fmt.Errorf("navigate.text applies to OCR POIs, not templates")
			}
		case "ocr_text", "screen_text":
			if strings.TrimSpace(g.Text) == "" || len(g.Text) > 64 {
				return fmt.Errorf("an OCR POI needs the map label as navigate.text (1–64 characters)")
			}
		default:
			return fmt.Errorf("navigate.poi must be a template, ocr_text, or screen_text ROI")
		}
		if steering != SteeringGround {
			return fmt.Errorf("map_poi targets use ground steering")
		}
	case TargetHUDMarker:
		if r.Navigation.HUDMarker == nil {
			return fmt.Errorf("hud_marker needs navigation.hud_marker")
		}
		if g.POI != "" || g.Text != "" {
			return fmt.Errorf("hud_marker targets come from navigation.hud_marker, not poi or text")
		}
		if r.Navigation.HUDMarker.Distance == "" && s.Until == nil {
			return fmt.Errorf("hud_marker without a distance readout needs an observed until condition")
		}
	case TargetWaypoints:
		return fmt.Errorf("waypoints are recipe-level navigation and cannot be a stage target")
	default:
		return fmt.Errorf("navigate.target must be map_poi or hud_marker")
	}
	if steering == SteeringFree6DOF && g.Target != TargetHUDMarker {
		return fmt.Errorf("free_6dof steering needs a hud_marker target")
	}
	return nil
}
