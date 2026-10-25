package recipe

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// UISelector associates visible section text with a geometrically detected
// adjacent square, complete circular row or endpoint of an aligned peer group.
// All relations use full-frame screen_text reading without per-page assets,
// rectangles or coordinate offsets.
type UISelector struct {
	AnchorPattern string `yaml:"anchor_pattern,omitempty" json:"anchor_pattern,omitempty"`
	Below         string `yaml:"below,omitempty" json:"below,omitempty"`
	Above         string `yaml:"above,omitempty" json:"above,omitempty"`
	Order         string `yaml:"order,omitempty" json:"order,omitempty"`
	Adjacent      string `yaml:"adjacent,omitempty" json:"adjacent,omitempty"`
	Shape         string `yaml:"shape" json:"shape"`
	Group         string `yaml:"group,omitempty" json:"group,omitempty"`
	ExpectedCount int    `yaml:"expected_count,omitempty" json:"expected_count,omitempty"`
	IndexROI      string `yaml:"index_roi,omitempty" json:"index_roi,omitempty"`
}

func (s UISelector) Validate() error {
	for _, label := range []string{s.Below, s.Above} {
		if label != "" && (strings.TrimSpace(label) == "" || utf8.RuneCountInString(label) > 64) {
			return fmt.Errorf("ui.selector boundary labels need 1–64 characters")
		}
	}
	if s.Shape == "circle" {
		if s.Below == "" || s.Above == "" || s.Order != "leftmost" && s.Order != "rightmost" {
			return fmt.Errorf("circle selector requires below, above and order: leftmost or rightmost")
		}
		if s.AnchorPattern != "" || s.Adjacent != "" {
			return fmt.Errorf("circle selector does not use anchor_pattern or adjacent")
		}
		if s.Order == "rightmost" {
			if s.Group != "aligned_peers" || s.ExpectedCount < 2 || s.ExpectedCount > 32 || s.IndexROI != "" {
				return fmt.Errorf("rightmost circle selector requires group: aligned_peers, expected_count between 2 and 32, and no index_roi")
			}
			return nil
		}
		if s.Group != "" {
			return fmt.Errorf("leftmost circle selector does not use group")
		}
		if s.ExpectedCount < 2 || s.ExpectedCount > 32 {
			return fmt.Errorf("circle selector expected_count must be between 2 and 32")
		}
		if s.IndexROI != "" && strings.TrimSpace(s.IndexROI) == "" {
			return fmt.Errorf("ui.selector.index_roi must name an ocr_number ROI")
		}
		return nil
	}
	if s.Shape != "square" {
		return fmt.Errorf("ui.selector.shape must be square or circle")
	}
	if s.ExpectedCount != 0 || s.IndexROI != "" || s.Group != "" {
		return fmt.Errorf("expected_count, index_roi and group are only supported for circle selectors")
	}
	if strings.TrimSpace(s.AnchorPattern) == "" || utf8.RuneCountInString(s.AnchorPattern) > 128 {
		return fmt.Errorf("ui.selector.anchor_pattern needs 1–128 characters")
	}
	if _, err := regexp.Compile(s.AnchorPattern); err != nil {
		return fmt.Errorf("ui.selector.anchor_pattern: %w", err)
	}
	if s.Order != "" && s.Order != "unique" && s.Order != "topmost" && s.Order != "bottommost" {
		return fmt.Errorf("ui.selector.order must be unique, topmost or bottommost")
	}
	if s.Adjacent != "left" && s.Adjacent != "right" {
		return fmt.Errorf("ui.selector.adjacent must be left or right")
	}
	return nil
}
