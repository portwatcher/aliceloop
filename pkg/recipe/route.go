package recipe

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Route is a recorded input sequence that starts from a deterministic reset
// point, such as a teleport landing, and ends only when the acceptance
// observation is confirmed. Elapsed time is never evidence of arrival.
type Route struct {
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// File references a recorded route; relative paths resolve against the recipe.
	File string `yaml:"file,omitempty" json:"file,omitempty"`
	// Steps holds inline recorded inputs when no file is used.
	Steps           []Step     `yaml:"steps,omitempty" json:"steps,omitempty"`
	Accept          *Condition `yaml:"accept" json:"accept"`
	AcceptTimeoutMS int        `yaml:"accept_timeout_ms" json:"accept_timeout_ms"`
	// MotionROI overrides navigation.motion_roi for drift checks during replay.
	MotionROI string `yaml:"motion_roi,omitempty" json:"motion_roi,omitempty"`
}

// RouteFile is the on-disk form shared by human recordings and traced runs.
type RouteFile struct {
	Version    string `json:"version"`
	Name       string `json:"name"`
	Anchor     string `json:"anchor,omitempty"`
	Source     string `json:"source"`
	RecordedAt string `json:"recorded_at"`
	Steps      []Step `json:"steps"`
}

const RouteFileVersion = "1.0"

func NewRouteFile(name, anchor, source string, steps []Step) RouteFile {
	return RouteFile{Version: RouteFileVersion, Name: name, Anchor: anchor, Source: source, RecordedAt: time.Now().UTC().Format(time.RFC3339), Steps: steps}
}

// ValidateRouteSteps rejects inputs a recording cannot contain: nested replays
// and observation waits belong to the recipe, not to the recorded motion.
func ValidateRouteSteps(steps []Step) error {
	if len(steps) == 0 {
		return fmt.Errorf("route needs recorded steps")
	}
	if len(steps) > 4096 {
		return fmt.Errorf("route exceeds 4096 steps")
	}
	for i, s := range steps {
		if s.Action == "replay" || s.Action == "wait_until" || s.Action == "tap_text" || s.Action == "tap_ocr_text" {
			return fmt.Errorf("route step %d: %s is not a recordable input", i, s.Action)
		}
		if err := s.Validate(); err != nil {
			return fmt.Errorf("route step %d: %w", i, err)
		}
	}
	return nil
}

func (f RouteFile) Validate() error {
	if f.Version != RouteFileVersion {
		return fmt.Errorf("unsupported route version %q (expected %s)", f.Version, RouteFileVersion)
	}
	if f.Name == "" || len(f.Name) > 128 {
		return fmt.Errorf("route name must contain 1–128 characters")
	}
	return ValidateRouteSteps(f.Steps)
}

func LoadRouteFile(path string) (RouteFile, error) {
	var f RouteFile
	b, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err = json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("decode route %s: %w", path, err)
	}
	if err = f.Validate(); err != nil {
		return f, fmt.Errorf("route %s: %w", path, err)
	}
	return f, nil
}

func SaveRouteFile(path string, f RouteFile) error {
	if err := f.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWrite(path, b)
}

// ResolveRoutes loads referenced route files so the runner receives complete
// step lists. Inline routes are returned unchanged.
func ResolveRoutes(r *Recipe, baseDir string) (map[string]Route, error) {
	out := make(map[string]Route, len(r.Routes))
	for name, route := range r.Routes {
		if route.File != "" {
			path := route.File
			if !filepath.IsAbs(path) {
				path = filepath.Join(baseDir, path)
			}
			f, err := LoadRouteFile(path)
			if err != nil {
				return nil, fmt.Errorf("route %s: %w", name, err)
			}
			route.Steps = f.Steps
		}
		out[name] = route
	}
	return out, nil
}

func (r Recipe) validateRoutes() error {
	for name, route := range r.Routes {
		if name == "" || len(name) > 64 {
			return fmt.Errorf("invalid route name %q", name)
		}
		if (route.File == "") == (len(route.Steps) == 0) {
			return fmt.Errorf("route %s needs exactly one of file or steps", name)
		}
		if len(route.Steps) > 0 {
			if err := ValidateRouteSteps(route.Steps); err != nil {
				return fmt.Errorf("route %s: %w", name, err)
			}
		}
		if route.Accept == nil {
			return fmt.Errorf("route %s needs an accept observation; elapsed time does not confirm arrival", name)
		}
		if err := route.Accept.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("route %s accept: %w", name, err)
		}
		if route.AcceptTimeoutMS < 1 || route.AcceptTimeoutMS > 300000 {
			return fmt.Errorf("route %s needs accept_timeout_ms in 1–300000", name)
		}
		if route.MotionROI != "" {
			if roi, ok := r.Perception.ROIs[route.MotionROI]; !ok || roi.Type != "motion" {
				return fmt.Errorf("route %s motion_roi must name a motion ROI", name)
			}
		}
	}
	return nil
}
