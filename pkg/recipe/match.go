package recipe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func (roi ROI) validateMatches() error {
	if roi.Sampling != "" && (roi.Sampling != "half_pixel" || roi.Type != "template" || roi.Rotations != 0) {
		return fmt.Errorf("sampling only supports half_pixel on a non-rotated template")
	}
	if roi.MaxMatches < 0 || roi.MaxMatches > 64 || (roi.MaxMatches != 0 && roi.Type != "template") {
		return fmt.Errorf("max_matches requires a template and a limit in 1–64")
	}
	if roi.MaxMatches > 1 && roi.Rotations != 0 {
		return fmt.Errorf("multiple template matches do not support rotations")
	}
	if roi.Type == "template" && (!finite(roi.Threshold) || roi.Threshold < 0 || roi.Threshold > 1) {
		return fmt.Errorf("template threshold must be 0–1")
	}
	return nil
}

func (s Step) validateMatch() error {
	if s.Action != "tap_match" {
		if s.NearestTo != "" || s.AnchorText != "" || s.DistanceGap != 0 {
			return fmt.Errorf("nearest_to, anchor_text and distance_gap require tap_match")
		}
		return nil
	}
	if strings.TrimSpace(s.ROI) == "" || len(s.ROI) > 64 || len(s.NearestTo) > 64 {
		return fmt.Errorf("tap_match needs an roi name and optional nearest_to name, each up to 64 bytes")
	}
	if !finite(s.DistanceGap) || s.DistanceGap < 0 || s.DistanceGap > 1 {
		return fmt.Errorf("tap_match distance_gap must be 0–1 (default 0.1)")
	}
	if s.NearestTo == "" && (s.AnchorText != "" || s.DistanceGap != 0) {
		return fmt.Errorf("tap_match anchor_text and distance_gap require nearest_to")
	}
	if utf8.RuneCountInString(s.AnchorText) > 64 {
		return fmt.Errorf("tap_match anchor_text is limited to 64 characters")
	}
	if s.X != 0 || s.Y != 0 || s.X1 != 0 || s.Y1 != 0 || s.X2 != 0 || s.Y2 != 0 || s.DX != 0 || s.DY != 0 || s.Key != "" || s.Text != "" || s.Repeat != 0 || s.DurationMS != 0 || s.IntervalMS != 0 {
		return fmt.Errorf("tap_match takes observed targets, without coordinates, keys, text, repeat or duration")
	}
	return nil
}

func (r Recipe) validateMatchTarget(s Step) error {
	if s.Action != "tap_match" {
		return nil
	}
	target, ok := r.Perception.ROIs[s.ROI]
	if !ok || target.Type != "template" || target.Rotations != 0 {
		return fmt.Errorf("tap_match roi must name a non-rotated template")
	}
	if s.NearestTo == "" {
		return nil
	}
	if s.NearestTo == s.ROI {
		return fmt.Errorf("tap_match nearest_to must be a separate anchor")
	}
	anchor, ok := r.Perception.ROIs[s.NearestTo]
	if !ok {
		return fmt.Errorf("tap_match nearest_to must name an ROI")
	}
	switch anchor.Type {
	case "template":
		if anchor.Rotations != 0 || s.AnchorText != "" {
			return fmt.Errorf("tap_match template anchor must be non-rotated, without anchor_text")
		}
	case "screen_text":
		if strings.TrimSpace(s.AnchorText) == "" {
			return fmt.Errorf("tap_match screen_text anchor needs anchor_text")
		}
	default:
		return fmt.Errorf("tap_match anchor must be a template or screen_text ROI")
	}
	return nil
}
