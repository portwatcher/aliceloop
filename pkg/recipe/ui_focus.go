package recipe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// UIFocus selects a visible row through an observed adjacent key hint. One
// scroll notch is followed by a new observation; a verified target is activated
// once with that key, and only the stage's real until can prove completion.
type UIFocus struct {
	KeyHint  string `yaml:"key_hint" json:"key_hint"`
	Target   string `yaml:"target" json:"target"`
	ScrollDY int    `yaml:"scroll_dy" json:"scroll_dy"`
	MaxSteps int    `yaml:"max_steps" json:"max_steps"`
}

// UIFocusReading is reserved for fresh focus evidence, never a per-page ROI.
const UIFocusReading = "ui_focus"

func (f UIFocus) Validate() error {
	if len(f.KeyHint) != 1 || f.KeyHint[0] < 'A' || f.KeyHint[0] > 'Z' {
		return fmt.Errorf("ui.focus.key_hint needs one uppercase letter key")
	}
	if strings.TrimSpace(f.Target) == "" || utf8.RuneCountInString(f.Target) > 64 {
		return fmt.Errorf("ui.focus.target needs 1–64 characters")
	}
	if f.ScrollDY != -1 && f.ScrollDY != 1 || f.MaxSteps < 1 || f.MaxSteps > 32 {
		return fmt.Errorf("ui.focus needs scroll_dy -1 or 1 and max_steps 1–32")
	}
	return nil
}

func (r Recipe) validateUIFocus(s Stage, roi string) error {
	g := s.UI
	if g.Focus == nil {
		return nil
	}
	if err := g.Focus.Validate(); err != nil {
		return err
	}
	if g.Selector != nil || len(g.Path) != 0 || r.Perception.ROIs[roi].Rect != [4]float64{0, 0, 1, 1} {
		return fmt.Errorf("ui.focus uses full-frame screen_text without path or selector")
	}
	if _, exists := r.Perception.ROIs[UIFocusReading]; exists {
		return fmt.Errorf("ui_focus is reserved for observed UI focus")
	}
	if source := r.Perception.ROIs[roi]; r.MapOnlyROIs()[roi] || len(source.Stages) > 0 && !containsName(source.Stages, s.ID) {
		return fmt.Errorf("ui.focus screen_text must be active in the current stage")
	}
	if s.Until == nil || !r.requiresWorldObservation(*s.Until, r.MapOnlyROIs(), 0) {
		return fmt.Errorf("ui.focus until needs positive observed completion")
	}
	if err := s.Until.Validate(r.Perception.ROIs); err != nil {
		return err
	}
	if withoutActionHistory(*s.Until).Match(map[string]string{roi: strings.TrimSpace(g.Focus.Target)}, "") {
		return fmt.Errorf("ui.focus target label alone cannot prove completion")
	}
	return nil
}
