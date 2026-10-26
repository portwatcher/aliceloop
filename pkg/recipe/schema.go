// Package recipe defines the versioned, declarative task format.
package recipe

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
)

type Recipe struct {
	Version     string     `yaml:"version" json:"version"`
	Name        string     `yaml:"name" json:"name"`
	Description string     `yaml:"description,omitempty" json:"description,omitempty"`
	Target      Target     `yaml:"target" json:"target"`
	Perception  Perception `yaml:"perception" json:"perception"`
	Knowledge   Knowledge  `yaml:"knowledge" json:"knowledge"`
	Navigation  Navigation `yaml:"navigation" json:"navigation"`
	Goal        *Condition `yaml:"goal,omitempty" json:"goal,omitempty"`
	Choices     []Choice   `yaml:"choices" json:"choices"`
	// Tasks without coordinates finish after these choices have executed once, in order.
	Tasks  []string `yaml:"tasks,omitempty" json:"tasks,omitempty"`
	Stages []Stage  `yaml:"stages,omitempty" json:"stages,omitempty"`
	// Escalation bounds what happens when the recipe stops making progress.
	Escalation *Escalation `yaml:"escalation,omitempty" json:"escalation,omitempty"`
	// Plan is the macro task tracker; see plan.go.
	Plan []PlanItem `yaml:"plan,omitempty" json:"plan,omitempty"`
}

// Stages keep multi-screen routines ordered and advance only after observing
// their completion condition. A final stage may end with a complete choice.
// A stage can be a navigation leg (navigate) or a UI navigation leg (ui).
type Stage struct {
	ID          string         `yaml:"id" json:"id"`
	Until       *Condition     `yaml:"until,omitempty" json:"until,omitempty"`
	Navigate    *NavigateGoal  `yaml:"navigate,omitempty" json:"navigate,omitempty"`
	UI          *UIGoal        `yaml:"ui,omitempty" json:"ui,omitempty"`
	Repeat      *StageRepeat   `yaml:"repeat,omitempty" json:"repeat,omitempty"`
	Snapshot    []string       `yaml:"snapshot,omitempty" json:"snapshot,omitempty"`
	VerifyDelta []NumericDelta `yaml:"verify_delta,omitempty" json:"verify_delta,omitempty"`
}
type Target struct {
	Driver      string `yaml:"driver" json:"driver"`
	Platform    string `yaml:"platform" json:"platform"`
	ADBSerial   string `yaml:"adb_serial,omitempty" json:"adb_serial,omitempty"`
	ADBConfig   string `yaml:"adb_config,omitempty" json:"adb_config,omitempty"`
	WindowTitle string `yaml:"window_title,omitempty" json:"window_title,omitempty"`
	// ControllerURL reuses a dedicated, already connected local console for
	// bounded target I/O while perception and decisions run in this process.
	ControllerURL   string `yaml:"controller_url,omitempty" json:"controller_url,omitempty"`
	ScreencapMethod uint64 `yaml:"screencap_method,omitempty" json:"screencap_method,omitempty"`
	InputMethod     uint64 `yaml:"input_method,omitempty" json:"input_method,omitempty"`
	KeyboardMethod  uint64 `yaml:"keyboard_method,omitempty" json:"keyboard_method,omitempty"`
	ScreenWidth     int    `yaml:"screen_width" json:"screen_width"`
	ScreenHeight    int    `yaml:"screen_height" json:"screen_height"`
}
type Perception struct {
	TickIntervalMS    int            `yaml:"tick_interval_ms" json:"tick_interval_ms"`
	MaxPlausibleSpeed float64        `yaml:"max_plausible_speed,omitempty" json:"max_plausible_speed,omitempty"`
	ROIs              map[string]ROI `yaml:"rois" json:"rois"`
}
type ROI struct {
	Rect      [4]float64 `yaml:"rect" json:"rect"`
	Type      string     `yaml:"type" json:"type"`
	Template  string     `yaml:"template,omitempty" json:"template,omitempty"`
	Color     string     `yaml:"color,omitempty" json:"color,omitempty"`
	Tolerance float64    `yaml:"tolerance,omitempty" json:"tolerance,omitempty"`
	Model     string     `yaml:"model,omitempty" json:"model,omitempty"`
	Threshold float64    `yaml:"threshold,omitempty" json:"threshold,omitempty"`
	// ColorAxis projects numeric color coverage onto columns or rows.
	ColorAxis   string          `yaml:"color_axis,omitempty" json:"color_axis,omitempty"`
	MinCoverage float64         `yaml:"min_coverage,omitempty" json:"min_coverage,omitempty"`
	Rank        *ColorRank      `yaml:"rank,omitempty" json:"rank,omitempty"`
	Component   *ColorComponent `yaml:"component,omitempty" json:"component,omitempty"`
	// Rotations matches a template at this many evenly spaced orientations
	// (template drawn pointing up); the reading reports the best angle.
	Rotations int `yaml:"rotations,omitempty" json:"rotations,omitempty"`
	// MaxMatches keeps distinct template occurrences (2–64). Zero or one
	// preserves single-best recognition; overflow is an error, not truncation.
	MaxMatches int `yaml:"max_matches,omitempty" json:"max_matches,omitempty"`
	// Sampling opts non-rotated templates into the four half-pixel phases.
	// Empty preserves the integer matcher.
	Sampling string `yaml:"sampling,omitempty" json:"sampling,omitempty"`
	// AnchorText selects an OCR column by its label, useful for moving UI cards.
	AnchorText      string   `yaml:"anchor_text,omitempty" json:"anchor_text,omitempty"`
	AnchorTolerance float64  `yaml:"anchor_tolerance,omitempty" json:"anchor_tolerance,omitempty"`
	Stages          []string `yaml:"stages,omitempty" json:"stages,omitempty"`
	MinIncrease     float64  `yaml:"min_increase,omitempty" json:"min_increase,omitempty"`
	// TextPattern keeps a single matching substring and rejects missing or
	// ambiguous OCR matches, e.g. a balance/cost pair beside a noisy icon.
	TextPattern string `yaml:"text_pattern,omitempty" json:"text_pattern,omitempty"`
	// TextGroup selects a nonempty capture from the unique complete match.
	// Zero preserves the entire-match behavior; positive groups need a pattern.
	TextGroup int `yaml:"text_group,omitempty" json:"text_group,omitempty"`
}
type Knowledge struct {
	GameRules string `yaml:"game_rules" json:"game_rules"`
}
type Navigation struct {
	ArrivalRadius      float64    `yaml:"arrival_radius" json:"arrival_radius"`
	StuckThresholdDist float64    `yaml:"stuck_threshold_dist" json:"stuck_threshold_dist"`
	StuckTicks         int        `yaml:"stuck_ticks" json:"stuck_ticks"`
	Waypoints          []Waypoint `yaml:"waypoints" json:"waypoints"`
	// MotionROI names a motion ROI whose stillness after a moving choice marks
	// the actor stuck when no coordinate HUD exists. The threshold is a
	// 0–1 luminance change (default 0.01).
	MotionROI            string  `yaml:"motion_roi,omitempty" json:"motion_roi,omitempty"`
	MotionStuckThreshold float64 `yaml:"motion_stuck_threshold,omitempty" json:"motion_stuck_threshold,omitempty"`
	// Localizer, Steering, and the target sources are described in
	// navigation.go.
	Localizer string     `yaml:"localizer,omitempty" json:"localizer,omitempty"`
	Steering  string     `yaml:"steering,omitempty" json:"steering,omitempty"`
	Map       *MapView   `yaml:"map,omitempty" json:"map,omitempty"`
	HUDMarker *HUDMarker `yaml:"hud_marker,omitempty" json:"hud_marker,omitempty"`
	// HeadingROI names a rotated template ROI, such as a north-up minimap
	// arrow, that reads the heading on every frame.
	HeadingROI string   `yaml:"heading_roi,omitempty" json:"heading_roi,omitempty"`
	Controls   Controls `yaml:"controls,omitempty" json:"controls,omitempty"`
}
type Point struct {
	X float64 `yaml:"x" json:"x"`
	Y float64 `yaml:"y" json:"y"`
	Z float64 `yaml:"z" json:"z"`
}
type Waypoint struct {
	ID      string  `yaml:"id" json:"id"`
	X       float64 `yaml:"x" json:"x"`
	Y       float64 `yaml:"y" json:"y"`
	Z       float64 `yaml:"z" json:"z"`
	Tag     string  `yaml:"tag,omitempty" json:"tag,omitempty"`
	Cluster string  `yaml:"cluster,omitempty" json:"cluster,omitempty"`
}

func (w Waypoint) Point() Point { return Point{w.X, w.Y, w.Z} }

type Choice struct {
	ID                  string     `yaml:"id" json:"id"`
	Stage               string     `yaml:"stage,omitempty" json:"stage,omitempty"`
	Description         string     `yaml:"description" json:"description"`
	When                *Condition `yaml:"when,omitempty" json:"when,omitempty"`
	Reflex              bool       `yaml:"reflex,omitempty" json:"reflex,omitempty"`
	StopAfter           bool       `yaml:"stop_after,omitempty" json:"stop_after,omitempty"`
	StopTimeoutMS       int        `yaml:"stop_timeout_ms,omitempty" json:"stop_timeout_ms,omitempty"`
	CooldownMS          int        `yaml:"cooldown_ms,omitempty" json:"cooldown_ms,omitempty"`
	Complete            bool       `yaml:"complete,omitempty" json:"complete,omitempty"`
	Fallback            bool       `yaml:"fallback,omitempty" json:"fallback,omitempty"`
	MarkWaypointVisited bool       `yaml:"mark_waypoint_visited,omitempty" json:"mark_waypoint_visited,omitempty"`
	// Moves marks a choice expected to displace the view; motion stuck
	// detection only counts stillness after such choices.
	Moves bool   `yaml:"moves,omitempty" json:"moves,omitempty"`
	Steps []Step `yaml:"steps" json:"steps"`
}
type Step struct {
	Action       string        `yaml:"action" json:"action"`
	X            int           `yaml:"x,omitempty" json:"x,omitempty"`
	Y            int           `yaml:"y,omitempty" json:"y,omitempty"`
	X1           int           `yaml:"x1,omitempty" json:"x1,omitempty"`
	Y1           int           `yaml:"y1,omitempty" json:"y1,omitempty"`
	X2           int           `yaml:"x2,omitempty" json:"x2,omitempty"`
	Y2           int           `yaml:"y2,omitempty" json:"y2,omitempty"`
	DX           int           `yaml:"dx,omitempty" json:"dx,omitempty"`
	DY           int           `yaml:"dy,omitempty" json:"dy,omitempty"`
	Key          string        `yaml:"key,omitempty" json:"key,omitempty"`
	Text         string        `yaml:"text,omitempty" json:"text,omitempty"`
	ROI          string        `yaml:"roi,omitempty" json:"roi,omitempty"`
	NearestTo    string        `yaml:"nearest_to,omitempty" json:"nearest_to,omitempty"`
	AnchorText   string        `yaml:"anchor_text,omitempty" json:"anchor_text,omitempty"`
	DistanceGap  float64       `yaml:"distance_gap,omitempty" json:"distance_gap,omitempty"`
	Repeat       int           `yaml:"repeat,omitempty" json:"repeat,omitempty"`
	DurationMS   int           `yaml:"duration_ms,omitempty" json:"duration_ms,omitempty"`
	IntervalMS   int           `yaml:"interval_ms,omitempty" json:"interval_ms,omitempty"`
	Until        *Condition    `yaml:"until,omitempty" json:"until,omitempty"`
	TimeoutMS    int           `yaml:"timeout_ms,omitempty" json:"timeout_ms,omitempty"`
	Timing       string        `yaml:"timing,omitempty" json:"timing,omitempty"`
	Require      *Condition    `yaml:"require,omitempty" json:"require,omitempty"`
	TextRelation *TextRelation `yaml:"text_relation,omitempty" json:"text_relation,omitempty"`
	Cases        []StepCase    `yaml:"cases,omitempty" json:"cases,omitempty"`
}

func (r *Recipe) Defaults() {
	if r.Target.Driver == "" {
		r.Target.Driver = "auto"
	}
	if r.Perception.TickIntervalMS == 0 {
		r.Perception.TickIntervalMS = 250
	}
	if r.Perception.MaxPlausibleSpeed == 0 {
		r.Perception.MaxPlausibleSpeed = 100
	}
	if r.Navigation.ArrivalRadius == 0 {
		r.Navigation.ArrivalRadius = 4
	}
	if r.Navigation.StuckThresholdDist == 0 {
		r.Navigation.StuckThresholdDist = .6
	}
	if r.Navigation.StuckTicks == 0 {
		r.Navigation.StuckTicks = 4
	}
	if r.Navigation.MotionStuckThreshold == 0 {
		r.Navigation.MotionStuckThreshold = .01
	}
}
func finite(n float64) bool { return !math.IsNaN(n) && !math.IsInf(n, 0) }
func validColorSpec(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "gold_flash", "yellow_flash", "red_flash", "blue_flash":
		return true
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
func (r Recipe) Validate() error {
	if err := r.Target.validateControllerURL(); err != nil {
		return err
	}
	if r.Version != "1.0" {
		return fmt.Errorf("unsupported recipe version %q (expected 1.0)", r.Version)
	}
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > 128 {
		return fmt.Errorf("name must contain 1–128 characters")
	}
	switch r.Target.Driver {
	case "auto", "maa", "maa_adb", "maa_win32", "adb", "win32", "sim":
	default:
		return fmt.Errorf("unknown driver %q", r.Target.Driver)
	}
	if r.Target.Driver != "sim" && r.Target.Platform != "android" && r.Target.Platform != "windows" {
		return fmt.Errorf("target.platform must be android or windows")
	}
	if r.Target.ScreenWidth < 0 || r.Target.ScreenHeight < 0 {
		return fmt.Errorf("screen dimensions cannot be negative")
	}
	if r.Target.ADBConfig != "" {
		var cfg map[string]any
		if e := json.Unmarshal([]byte(r.Target.ADBConfig), &cfg); e != nil || cfg == nil {
			return fmt.Errorf("target.adb_config must be a JSON object")
		}
	}
	if r.Perception.TickIntervalMS < 1 || r.Perception.TickIntervalMS > 60000 {
		return fmt.Errorf("tick interval must be 1–60000ms")
	}
	if !finite(r.Perception.MaxPlausibleSpeed) || r.Perception.MaxPlausibleSpeed <= 0 {
		return fmt.Errorf("max_plausible_speed must be positive")
	}
	if !finite(r.Navigation.ArrivalRadius) || r.Navigation.ArrivalRadius <= 0 || !finite(r.Navigation.StuckThresholdDist) || r.Navigation.StuckThresholdDist < 0 || r.Navigation.StuckTicks < 1 {
		return fmt.Errorf("invalid navigation thresholds")
	}
	coords := false
	for name, roi := range r.Perception.ROIs {
		if err := roi.validateMatches(); err != nil {
			return fmt.Errorf("ROI %s: %w", name, err)
		}
		if err := roi.validateColorMeasure(); err != nil {
			return fmt.Errorf("ROI %s: %w", name, err)
		}
		if err := roi.validateColorComponent(); err != nil {
			return fmt.Errorf("ROI %s: %w", name, err)
		}
		if roi.TextGroup < 0 || roi.TextGroup > 0 && roi.TextPattern == "" {
			return fmt.Errorf("ROI %s: text_group needs a nonnegative group and text_pattern", name)
		}
		if roi.TextPattern != "" {
			if roi.Type != "ocr_text" && roi.Type != "ocr_number" {
				return fmt.Errorf("ROI %s: text_pattern requires OCR text or number", name)
			}
			pattern, err := regexp.Compile(roi.TextPattern)
			if err != nil {
				return fmt.Errorf("ROI %s: text_pattern: %w", name, err)
			}
			if roi.TextGroup > pattern.NumSubexp() {
				return fmt.Errorf("ROI %s: text_group exceeds the pattern's capture groups", name)
			}
		}
		if !finite(roi.MinIncrease) || roi.MinIncrease < 0 || roi.MinIncrease > 1 || (roi.MinIncrease > 0 && roi.Type != "color") {
			return fmt.Errorf("ROI %s: min_increase requires color and a fraction in 0–1", name)
		}
		if roi.Rotations != 0 && (roi.Type != "template" || roi.Rotations < 4 || roi.Rotations > 72) {
			return fmt.Errorf("ROI %s: rotations requires a template and 4–72 orientations", name)
		}
		if roi.AnchorText != "" && roi.Type != "ocr_text" {
			return fmt.Errorf("ROI %s: anchor_text requires ocr_text", name)
		}
		if !finite(roi.AnchorTolerance) || roi.AnchorTolerance < 0 || roi.AnchorTolerance > 1 {
			return fmt.Errorf("ROI %s: anchor_tolerance must be 0–1", name)
		}
		if len(name) > 64 {
			return fmt.Errorf("ROI name too long")
		}
		for _, v := range roi.Rect {
			if !finite(v) || v < 0 {
				return fmt.Errorf("ROI %s has invalid bounds", name)
			}
		}
		if roi.Rect[2] <= 0 || roi.Rect[3] <= 0 {
			return fmt.Errorf("ROI %s must have positive size", name)
		}
		switch roi.Type {
		case "ocr_coords":
			coords = true
		case "ocr_text", "ocr_number":
		case "template":
			if roi.Template == "" {
				return fmt.Errorf("ROI %s needs a template", name)
			}
		case "screen_text", "color_component":
		case "color", "color_fraction", "color_rank":
			if !validColorSpec(roi.Color) {
				return fmt.Errorf("ROI %s needs a valid #RRGGBB color or preset (gold_flash, red_flash, blue_flash)", name)
			}
			if !finite(roi.Tolerance) || roi.Tolerance < 0 || roi.Tolerance > 1 {
				return fmt.Errorf("ROI %s has invalid color tolerance", name)
			}
		case "yolo":
		case "motion":
			if roi.Threshold != 0 || roi.Template != "" || roi.Color != "" || roi.Model != "" {
				return fmt.Errorf("ROI %s: motion ROIs read a numeric change score; use min/max conditions instead of threshold", name)
			}
		default:
			return fmt.Errorf("unknown ROI type %q", roi.Type)
		}
	}
	if len(r.Navigation.Waypoints) > 0 && !coords {
		return fmt.Errorf("navigation requires an ocr_coords ROI")
	}
	if r.Navigation.MotionROI != "" {
		if roi, ok := r.Perception.ROIs[r.Navigation.MotionROI]; !ok || roi.Type != "motion" {
			return fmt.Errorf("navigation.motion_roi must name a motion ROI")
		}
	}
	if !finite(r.Navigation.MotionStuckThreshold) || r.Navigation.MotionStuckThreshold < 0 || r.Navigation.MotionStuckThreshold > 1 {
		return fmt.Errorf("navigation.motion_stuck_threshold must be 0–1")
	}
	if err := r.validateEscalation(); err != nil {
		return err
	}
	if err := r.validateNavigation(); err != nil {
		return err
	}
	if r.Goal != nil {
		if err := r.Goal.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("goal: %w", err)
		}
	}
	ids := map[string]bool{}
	for _, w := range r.Navigation.Waypoints {
		if w.ID == "" || len(w.ID) > 64 || ids[w.ID] {
			return fmt.Errorf("invalid or duplicate waypoint ID %q", w.ID)
		}
		ids[w.ID] = true
		if !finite(w.X) || !finite(w.Y) || !finite(w.Z) {
			return fmt.Errorf("waypoint %s has nonfinite coordinates", w.ID)
		}
	}
	ids = map[string]bool{}
	stageIDs := map[string]bool{}
	if len(r.Stages) > 0 && len(r.Tasks) > 0 {
		return fmt.Errorf("stages and ordered tasks cannot be combined")
	}
	if len(r.Stages) > 0 && (len(r.Navigation.Waypoints) > 0 || r.Goal != nil) {
		return fmt.Errorf("stages use their own completion conditions and cannot be combined with waypoints or a global goal")
	}
	for i, stage := range r.Stages {
		if stage.ID == "" || len(stage.ID) > 64 || stageIDs[stage.ID] {
			return fmt.Errorf("invalid or duplicate stage ID %q", stage.ID)
		}
		stageIDs[stage.ID] = true
		if err := r.validateUI(stage); err != nil {
			return fmt.Errorf("stage %s: %w", stage.ID, err)
		}
		if stage.Until == nil {
			// A navigation leg without until completes on observed arrival.
			if i != len(r.Stages)-1 && stage.Navigate == nil {
				return fmt.Errorf("stage %s needs an until condition or a navigate goal", stage.ID)
			}
		} else if err := stage.Until.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("stage %s: %w", stage.ID, err)
		}
	}
	for name, roi := range r.Perception.ROIs {
		for _, stage := range roi.Stages {
			if !stageIDs[stage] {
				return fmt.Errorf("ROI %s refers to unknown stage %q", name, stage)
			}
		}
	}
	if err := r.validateStageRepeats(); err != nil {
		return err
	}
	if err := r.validateNumericStages(); err != nil {
		return err
	}
	for _, stage := range r.Stages {
		if stage.Until == nil {
			continue
		}
		for _, name := range stage.Until.ROIs() {
			allowed := r.Perception.ROIs[name].Stages
			if len(allowed) == 0 {
				continue
			}
			found := false
			for _, id := range allowed {
				if id == stage.ID {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("stage %s completion uses ROI %s outside its active stages", stage.ID, name)
			}
		}
	}
	if len(r.Choices) == 0 && !r.legsOnly() {
		return fmt.Errorf("at least one choice is required")
	}
	hasCompleteChoice, hasTerminalReflex := false, false
	for _, c := range r.Choices {
		if c.StopAfter && (!c.Reflex || c.Complete || c.StopTimeoutMS < 1 || c.StopTimeoutMS > 30000) {
			return fmt.Errorf("choice %s: stop_after requires reflex, stop_timeout_ms in 1–30000, and cannot combine with complete", c.ID)
		}
		if !c.StopAfter && c.StopTimeoutMS != 0 {
			return fmt.Errorf("choice %s: stop_timeout_ms requires stop_after", c.ID)
		}
		if c.StopAfter {
			hasTerminalReflex = true
			for _, task := range r.Tasks {
				if task == c.ID {
					return fmt.Errorf("choice %s: stop_after must be triggered by its observed guard, not an ordered task", c.ID)
				}
			}
		}
		if c.CooldownMS < 0 || c.CooldownMS > 60000 {
			return fmt.Errorf("choice %s: cooldown_ms must be 0–60000", c.ID)
		}
		if c.Stage != "" && !stageIDs[c.Stage] {
			return fmt.Errorf("choice %s refers to unknown stage %q", c.ID, c.Stage)
		}
		if c.Complete && len(r.Stages) > 0 && c.Stage != r.Stages[len(r.Stages)-1].ID {
			return fmt.Errorf("complete choice %s must belong to the final stage", c.ID)
		}
		if c.ID == "" || len(c.ID) > 64 || ids[c.ID] {
			return fmt.Errorf("invalid or duplicate choice ID %q", c.ID)
		}
		ids[c.ID] = true
		if c.Complete {
			hasCompleteChoice = true
		}
		if c.Reflex && c.When == nil {
			return fmt.Errorf("choice %s: reflex requires a when condition", c.ID)
		}
		if c.When != nil {
			if err := c.When.Validate(r.Perception.ROIs); err != nil {
				return fmt.Errorf("choice %s when: %w", c.ID, err)
			}
		}
		if len(c.Steps) == 0 {
			return fmt.Errorf("choice %s needs steps", c.ID)
		}
		if err := r.validateChoiceSteps(c); err != nil {
			return fmt.Errorf("choice %s: %w", c.ID, err)
		}
	}
	for _, id := range r.Tasks {
		if !ids[id] {
			return fmt.Errorf("task refers to unknown choice %q", id)
		}
	}
	if err := r.validatePlan(stageIDs); err != nil {
		return err
	}
	if last := len(r.Stages) - 1; last >= 0 && r.Stages[last].Until == nil && r.Stages[last].Navigate == nil && !hasCompleteChoice {
		return fmt.Errorf("final stage needs an until condition, a navigate goal, or a complete choice")
	}
	if len(r.Tasks) == 0 && len(r.Stages) == 0 && len(r.Navigation.Waypoints) == 0 && r.Goal == nil && !hasCompleteChoice && !hasTerminalReflex {
		return fmt.Errorf("recipe needs waypoints, an ordered tasks list, a goal condition, a complete choice, or a guarded terminal reflex")
	}
	return nil
}
func (s Step) Validate() error {
	return ValidateSteps([]Step{s})
}

func (s Step) validatePrimitive() error {
	if err := s.validateTextRelation(); err != nil {
		return err
	}
	if err := s.validateMatch(); err != nil {
		return err
	}
	if s.Timing != "" && s.Timing != "exact" && s.Timing != "humanized" {
		return fmt.Errorf("timing must be exact or humanized")
	}
	if s.Action != "wait_until" && (s.Until != nil || s.TimeoutMS != 0) {
		return fmt.Errorf("until and timeout_ms require wait_until")
	}
	if s.DurationMS < 0 || s.DurationMS > 300000 || s.IntervalMS < 0 || s.IntervalMS > 60000 || s.Repeat < 0 || s.Repeat > 100 {
		return fmt.Errorf("invalid duration, interval, or repeat")
	}
	switch s.Action {
	case "wait_until":
		if s.Until == nil || s.TimeoutMS < 1 || s.TimeoutMS > 300000 {
			return fmt.Errorf("wait_until needs until and timeout_ms in 1–300000")
		}
		if s.DurationMS != 0 || s.IntervalMS != 0 || s.Repeat != 0 {
			return fmt.Errorf("wait_until uses timeout_ms, without duration_ms, interval_ms, or repeat")
		}
		// Validate structure here; the containing recipe checks declared ROIs.
		return s.Until.validateDepth(nil, 0)
	case "tap", "tap_match", "mouse_move_rel", "wait", "mouse_click":
	case "mouse_down", "mouse_up":
		if s.Key != "" && !IsMouseButton(s.Key) {
			return fmt.Errorf("%s key must be LMB, RMB, or MMB", s.Action)
		}
	case "wheel":
		return s.validateWheel()
	case "mouse_hold":
		if s.DurationMS < 1 {
			return fmt.Errorf("mouse_hold needs duration_ms")
		}
	case "swipe":
		if s.DurationMS < 1 {
			return fmt.Errorf("swipe needs duration_ms")
		}
	case "key_hold":
		if s.DurationMS < 1 {
			return fmt.Errorf("key_hold needs duration_ms")
		}
		fallthrough
	case "key_tap", "key_down", "key_up":
		if s.Key == "" {
			return fmt.Errorf("key is required")
		}
	case "text", "tap_text", "tap_ocr_text":
		if strings.TrimSpace(s.Text) == "" {
			return fmt.Errorf("text is required")
		}
	default:
		return fmt.Errorf("unknown action %q", s.Action)
	}
	return nil
}
