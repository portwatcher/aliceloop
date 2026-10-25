package recipe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// UIGoal makes a stage a UI navigation leg without per-page ROIs. Each tick a
// screen_text ROI reads every text block on the frame; the blocks become
// candidate taps, ranked by the decider against Goal, the plan item and the
// knowledge rules, and the chosen block is tapped until the stage's until is
// observed. Path lists the labels of a known menu chain in order: when one of
// them is visible the furthest one is tapped locally, without a decision
// request. When no path label is visible, the engine waits and observes again;
// it never ranks unrelated text or unguarded choices. Unchanged waits share
// the UI no-progress limit. Labels containing an Avoid entry are never candidates.
type UIGoal struct {
	Goal     string      `yaml:"goal" json:"goal"`
	Path     []string    `yaml:"path,omitempty" json:"path,omitempty"`
	ROI      string      `yaml:"roi,omitempty" json:"roi,omitempty"`
	Avoid    []string    `yaml:"avoid,omitempty" json:"avoid,omitempty"`
	Selector *UISelector `yaml:"selector,omitempty" json:"selector,omitempty"`
	Focus    *UIFocus    `yaml:"focus,omitempty" json:"focus,omitempty"`
	Require  *Condition  `yaml:"require,omitempty" json:"require,omitempty"`
}

const (
	maxUIPath  = 16
	maxUIAvoid = 32
)

// ScreenTextROI resolves the ROI a UI goal reads: the named one, or the
// recipe's only screen_text ROI.
func (r Recipe) ScreenTextROI(g UIGoal) (string, error) {
	if g.ROI != "" {
		if roi, ok := r.Perception.ROIs[g.ROI]; !ok || roi.Type != "screen_text" {
			return "", fmt.Errorf("ui.roi must name a screen_text ROI")
		}
		return g.ROI, nil
	}
	found := ""
	for name, roi := range r.Perception.ROIs {
		if roi.Type != "screen_text" {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("several screen_text ROIs exist; name one in ui.roi")
		}
		found = name
	}
	if found == "" {
		return "", fmt.Errorf("ui needs a screen_text ROI, e.g. screen: {rect: [0, 0, 1, 1], type: screen_text}")
	}
	return found, nil
}

// legsOnly reports whether every stage is a navigation or UI leg, whose
// actions the engine derives; such a recipe needs no choices of its own.
func (r Recipe) legsOnly() bool {
	for _, s := range r.Stages {
		if s.Navigate == nil && s.UI == nil {
			return false
		}
	}
	return len(r.Stages) > 0
}

func (r Recipe) validateUI(s Stage) error {
	g := s.UI
	if g == nil {
		return nil
	}
	if strings.TrimSpace(g.Goal) == "" || utf8.RuneCountInString(g.Goal) > 300 {
		return fmt.Errorf("ui.goal needs 1–300 characters")
	}
	if g.Selector != nil {
		if err := g.Selector.Validate(); err != nil {
			return err
		}
		if len(g.Path) != 0 {
			return fmt.Errorf("ui.selector and ui.path are alternative selection methods")
		}
		if name := g.Selector.IndexROI; name != "" {
			roi, ok := r.Perception.ROIs[name]
			if !ok || roi.Type != "ocr_number" {
				return fmt.Errorf("ui.selector.index_roi must name an ocr_number ROI")
			}
			if len(roi.Stages) > 0 {
				active := false
				for _, id := range roi.Stages {
					active = active || id == s.ID
				}
				if !active {
					return fmt.Errorf("ui.selector.index_roi %q is inactive in stage %q", name, s.ID)
				}
			}
		}
	}
	if len(g.Path) > maxUIPath || len(g.Avoid) > maxUIAvoid {
		return fmt.Errorf("ui allows %d path labels and %d avoid entries", maxUIPath, maxUIAvoid)
	}
	for _, list := range [][]string{g.Path, g.Avoid} {
		for _, label := range list {
			if strings.TrimSpace(label) == "" || utf8.RuneCountInString(label) > 64 {
				return fmt.Errorf("ui labels need 1–64 characters")
			}
		}
	}
	roi, err := r.ScreenTextROI(*g)
	if err != nil {
		return err
	}
	if g.Selector != nil && r.Perception.ROIs[roi].Rect != [4]float64{0, 0, 1, 1} {
		return fmt.Errorf("ui.selector requires full-frame screen_text, without a page-specific ROI")
	}
	if err := r.validateUIFocus(s, roi); err != nil {
		return err
	}
	if err := r.validateUIRequire(s, roi); err != nil {
		return err
	}
	if s.Until == nil {
		return fmt.Errorf("a ui stage needs an until condition that proves the goal was reached")
	}
	return nil
}
