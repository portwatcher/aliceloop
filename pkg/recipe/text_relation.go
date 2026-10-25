package recipe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// TextRelation restricts text candidates using another observed text block,
// without a page-specific ROI, fixed position or stored bounding box.
type TextRelation struct {
	Below string `yaml:"below" json:"below"`
}

func (s Step) validateTextRelation() error {
	if s.TextRelation == nil {
		return nil
	}
	if s.Action != "tap_text" && s.Action != "tap_ocr_text" {
		return fmt.Errorf("text_relation requires tap_text/tap_ocr_text")
	}
	if strings.TrimSpace(s.ROI) == "" {
		return fmt.Errorf("text_relation needs an explicit full-frame screen_text ROI")
	}
	anchor := strings.TrimSpace(s.TextRelation.Below)
	if anchor == "" || utf8.RuneCountInString(s.TextRelation.Below) > 64 {
		return fmt.Errorf("text_relation.below needs 1–64 characters")
	}
	return nil
}

func (r Recipe) validateTextRelationTarget(s Step) error {
	if s.TextRelation == nil {
		return nil
	}
	if err := s.validateTextRelation(); err != nil {
		return err
	}
	roi, ok := r.Perception.ROIs[s.ROI]
	if !ok || roi.Type != "screen_text" || roi.Rect != [4]float64{0, 0, 1, 1} {
		return fmt.Errorf("text_relation requires a declared full-frame screen_text ROI")
	}
	return nil
}
