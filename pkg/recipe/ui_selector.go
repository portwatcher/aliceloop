package recipe

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// UISelector associates a visible text row with a geometrically detected
// adjacent control. All relations use the current full-frame screen_text
// reading, without per-page assets, rectangles or coordinate offsets.
type UISelector struct {
	AnchorPattern string `yaml:"anchor_pattern" json:"anchor_pattern"`
	Below         string `yaml:"below,omitempty" json:"below,omitempty"`
	Above         string `yaml:"above,omitempty" json:"above,omitempty"`
	Order         string `yaml:"order,omitempty" json:"order,omitempty"`
	Adjacent      string `yaml:"adjacent" json:"adjacent"`
	Shape         string `yaml:"shape" json:"shape"`
}

func (s UISelector) Validate() error {
	if strings.TrimSpace(s.AnchorPattern) == "" || utf8.RuneCountInString(s.AnchorPattern) > 128 {
		return fmt.Errorf("ui.selector.anchor_pattern needs 1–128 characters")
	}
	if _, err := regexp.Compile(s.AnchorPattern); err != nil {
		return fmt.Errorf("ui.selector.anchor_pattern: %w", err)
	}
	for _, label := range []string{s.Below, s.Above} {
		if label != "" && (strings.TrimSpace(label) == "" || utf8.RuneCountInString(label) > 64) {
			return fmt.Errorf("ui.selector boundary labels need 1–64 characters")
		}
	}
	if s.Order != "" && s.Order != "unique" && s.Order != "topmost" && s.Order != "bottommost" {
		return fmt.Errorf("ui.selector.order must be unique, topmost or bottommost")
	}
	if s.Adjacent != "left" && s.Adjacent != "right" {
		return fmt.Errorf("ui.selector.adjacent must be left or right")
	}
	if s.Shape != "square" {
		return fmt.Errorf("ui.selector.shape must be square")
	}
	return nil
}
