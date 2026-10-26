package recipe

import (
	"fmt"
	"strings"
)

// MapTargetOcclusion enables short-lived tracking of a directly observed POI
// through player-marker occlusion. It does not relax template thresholds.
type MapTargetOcclusion struct {
	MaxFixes int `yaml:"max_fixes,omitempty" json:"max_fixes,omitempty"`
	MaxAgeMS int `yaml:"max_age_ms,omitempty" json:"max_age_ms,omitempty"`
}

func (p MapTargetOcclusion) Effective() MapTargetOcclusion {
	if p.MaxFixes == 0 {
		p.MaxFixes = 3
	}
	if p.MaxAgeMS == 0 {
		p.MaxAgeMS = 30000
	}
	return p
}

func (r Recipe) validateMapTargetOcclusion() error {
	p := r.Navigation.Map.TargetOcclusion
	if p == nil {
		return nil
	}
	if r.Perception.ROIs[r.Navigation.Map.Player].Sampling != "" {
		return fmt.Errorf("target_occlusion requires integer sampling for the player's alpha geometry")
	}
	if p.MaxFixes < 0 || p.MaxFixes > 8 || p.MaxAgeMS < 0 || p.MaxAgeMS > 60000 {
		return fmt.Errorf("navigation.map.target_occlusion needs max_fixes 1–8 and max_age_ms 1–60000 (zero uses defaults)")
	}
	mapOnly := r.MapOnlyROIs()
	for _, stage := range r.Stages {
		goal := stage.Navigate
		if goal == nil || goal.Target != TargetMapPOI {
			continue
		}
		roi := r.Perception.ROIs[goal.POI]
		if goal.Text != "" || roi.Type != "template" || roi.Rotations != 0 || roi.MaxMatches > 1 {
			return fmt.Errorf("stage %s: target_occlusion requires a single non-rotated POI template", stage.ID)
		}
		if stage.Until == nil {
			return fmt.Errorf("stage %s: target_occlusion requires observed world completion through until", stage.ID)
		}
		for _, name := range stage.Until.ROIs() {
			if mapOnly[name] {
				return fmt.Errorf("stage %s: target_occlusion until must use world observations, not map-only ROI %s", stage.ID, name)
			}
		}
		if !r.requiresWorldObservation(*stage.Until, mapOnly, 0) {
			return fmt.Errorf("stage %s: every target_occlusion until path needs a declared world observation", stage.ID)
		}
	}
	return nil
}

// Conditions combine their own predicates and All with AND, and Any with
// OR. A history-only branch must not turn an inferred arrival into success.
func (r Recipe) requiresWorldObservation(c Condition, mapOnly map[string]bool, depth int) bool {
	if depth > 8 {
		return false
	}
	world := func(name string) bool {
		_, declared := r.Perception.ROIs[name]
		return declared && name != StuckReading && !mapOnly[name]
	}
	positive := c.Contains != "" || strings.TrimSpace(c.Equals) != "" || c.Matches != "" || c.NotEmpty || c.Min != nil || c.Max != nil
	if positive && world(c.ROI) || c.Compare != nil && world(c.Compare.LeftROI) && world(c.Compare.RightROI) {
		return true
	}
	for _, child := range c.All {
		if r.requiresWorldObservation(child, mapOnly, depth+1) {
			return true
		}
	}
	if len(c.Any) == 0 {
		return false
	}
	for _, child := range c.Any {
		if !r.requiresWorldObservation(child, mapOnly, depth+1) {
			return false
		}
	}
	return true
}
