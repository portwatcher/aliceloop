package cond

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// ValidateInputGuard requires positive current evidence on every satisfying
// path. Nil ROIs validates structure only.
func (c Condition) ValidateInputGuard(rois map[string]ROI) error {
	if err := c.validateDepth(rois, 0); err != nil {
		return err
	}
	var check func(Condition) error
	check = func(p Condition) error {
		if p.LastAction != "" || p.Empty {
			return fmt.Errorf("input guards cannot use history or empty predicates")
		}
		if p.ROI != "" && rois != nil {
			roi := rois[p.ROI]
			if (p.Min != nil || p.Max != nil) && roi.Type != "ocr_number" && roi.Type != "color_fraction" && roi.Type != "color_rank" {
				return fmt.Errorf("numeric input guard needs a numeric ROI")
			}
		}
		for _, list := range [][]Condition{p.All, p.Any} {
			for _, child := range list {
				if err := check(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := check(c); err != nil {
		return err
	}
	if !positiveInputGuard(c) {
		return fmt.Errorf("input guard needs positive current evidence on every satisfying path")
	}
	return nil
}

func positiveInputGuard(c Condition) bool {
	if c.Compare != nil || c.ROI != "" && (strings.TrimSpace(c.Contains) != "" || strings.TrimSpace(c.Equals) != "" || c.Matches != "" || c.NotEmpty || c.Min != nil || c.Max != nil) {
		return true
	}
	for _, child := range c.All {
		if positiveInputGuard(child) {
			return true
		}
	}
	if len(c.Any) == 0 {
		return false
	}
	for _, child := range c.Any {
		if !positiveInputGuard(child) {
			return false
		}
	}
	return true
}

// EvaluateInputGuard distinguishes false evidence from an unknown reading.
// All referenced ROIs must come from the same capture, including unused Any
// alternatives. Numeric readings are strict decimals, never first-number OCR.
func (c Condition) EvaluateInputGuard(readings map[string]string, rois map[string]ROI) (bool, error) {
	if err := c.ValidateInputGuard(rois); err != nil {
		return false, err
	}
	for _, name := range c.ROIs() {
		text, found := readings[name]
		if !found || strings.TrimSpace(text) == "" {
			return false, fmt.Errorf("input guard observation %s is missing", name)
		}
		typ := rois[name].Type
		if typ == "ocr_number" || typ == "color_fraction" || typ == "color_rank" {
			if _, ok := strictCompareNumber(text); !ok {
				return false, fmt.Errorf("input guard observation %s is not one complete decimal", name)
			}
		}
	}
	return MatchStrict(c, readings), nil
}

// MatchStrict is Match with exact numeric bounds: a bounded reading must be
// one complete decimal, compared without float rounding or first-number
// extraction.
func MatchStrict(c Condition, readings map[string]string) bool {
	local := c
	local.All, local.Any, local.Min, local.Max = nil, nil, nil, nil
	if !local.Match(readings, "") {
		return false
	}
	if c.Min != nil || c.Max != nil {
		number, ok := strictCompareNumber(readings[c.ROI])
		if !ok {
			return false
		}
		bound := func(v float64) *big.Rat {
			n, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'f', -1, 64))
			return n
		}
		if c.Min != nil && number.Cmp(bound(*c.Min)) < 0 || c.Max != nil && number.Cmp(bound(*c.Max)) > 0 {
			return false
		}
	}
	for _, child := range c.All {
		if !MatchStrict(child, readings) {
			return false
		}
	}
	if len(c.Any) > 0 {
		for _, child := range c.Any {
			if MatchStrict(child, readings) {
				return true
			}
		}
		return false
	}
	return true
}
