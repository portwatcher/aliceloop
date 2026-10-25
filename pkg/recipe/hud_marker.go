package recipe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// EffectiveHUDMarker returns a copy of the current leg's marker settings.
// A stage override keeps the camera FOV but deliberately drops the global
// distance: a readout belonging to another target cannot prove arrival.
func (r Recipe) EffectiveHUDMarker(goal *NavigateGoal) *HUDMarker {
	var h HUDMarker
	if r.Navigation.HUDMarker != nil {
		h = *r.Navigation.HUDMarker
	}
	if goal != nil && goal.Target == TargetHUDMarker && goal.POI != "" {
		h.Marker, h.MarkerText, h.Distance = goal.POI, goal.Text, ""
	} else if r.Navigation.HUDMarker == nil {
		return nil
	}
	return &h
}

func (r Recipe) validateHUDMarker(h HUDMarker) error {
	roi, ok := r.Perception.ROIs[h.Marker]
	if !ok || (roi.Type != "template" && roi.Type != "color" && roi.Type != "color_component" && roi.Type != "screen_text") {
		return fmt.Errorf("hud_marker.marker must name a template, color, color_component, or screen_text ROI")
	}
	if roi.Type == "screen_text" {
		if strings.TrimSpace(h.MarkerText) == "" || utf8.RuneCountInString(h.MarkerText) > 64 || roi.Rect != [4]float64{0, 0, 1, 1} {
			return fmt.Errorf("screen_text HUD marker needs full-frame rect and marker_text of 1–64 characters")
		}
	} else if h.MarkerText != "" {
		return fmt.Errorf("hud_marker.marker_text requires a screen_text marker")
	}
	if h.Distance != "" {
		if roi, ok := r.Perception.ROIs[h.Distance]; !ok || (roi.Type != "ocr_number" && roi.Type != "ocr_text") {
			return fmt.Errorf("hud_marker.distance must name an ocr_number or ocr_text ROI")
		}
	}
	if !finite(h.FOVDeg) || h.FOVDeg < 0 || h.FOVDeg >= 180 {
		return fmt.Errorf("hud_marker.fov_deg must be below 180")
	}
	return nil
}

func (r Recipe) validateHUDStage(s Stage) error {
	g := s.Navigate
	if g.Text != "" && g.POI == "" {
		return fmt.Errorf("hud_marker navigate.text requires navigate.poi")
	}
	h := r.EffectiveHUDMarker(g)
	if h == nil {
		return fmt.Errorf("hud_marker needs navigation.hud_marker or a stage navigate.poi")
	}
	if err := r.validateHUDMarker(*h); err != nil {
		return err
	}
	if h.Distance == "" && s.Until == nil {
		return fmt.Errorf("hud_marker without a distance readout needs an observed until condition")
	}
	if h.MarkerText != "" || g.POI != "" {
		roi := r.Perception.ROIs[h.Marker]
		if s.Until == nil || r.MapOnlyROIs()[h.Marker] || len(roi.Stages) > 0 && !containsName(roi.Stages, s.ID) {
			return fmt.Errorf("HUD marker override or text target needs observed until and a current non-map ROI active in this stage")
		}
	}
	if h.MarkerText != "" {
		if err := s.Until.Validate(r.Perception.ROIs); err != nil {
			return err
		}
		if !r.requiresWorldObservation(*s.Until, r.MapOnlyROIs(), 0) {
			return fmt.Errorf("text HUD target until needs positive world evidence on every path")
		}
		if withoutActionHistory(*s.Until).Match(map[string]string{h.Marker: h.MarkerText}, "") {
			return fmt.Errorf("text HUD target label alone cannot prove arrival")
		}
	}
	return nil
}

// Ignore action-history constraints when checking whether the marker alone
// could masquerade as arrival after a previous command. Copy all children.
func withoutActionHistory(c Condition) Condition {
	c.LastAction = ""
	c.All, c.Any = append([]Condition(nil), c.All...), append([]Condition(nil), c.Any...)
	for i := range c.All {
		c.All[i] = withoutActionHistory(c.All[i])
	}
	for i := range c.Any {
		c.Any[i] = withoutActionHistory(c.Any[i])
	}
	return c
}
