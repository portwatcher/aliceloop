package recipe

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// NumericCompare compares two current-frame ocr_number readings. It accepts
// only complete signed decimal strings, without extracting a first number.
// There is no expression evaluation, arithmetic or state from previous frames.
type NumericCompare struct {
	LeftROI  string `yaml:"left_roi" json:"left_roi"`
	RightROI string `yaml:"right_roi" json:"right_roi"`
	Op       string `yaml:"op" json:"op"`
}

const maxCompareNumberChars = 128

var compareNumberPattern = regexp.MustCompile(`^[+-]?[0-9]+(?:\.[0-9]+)?$`)

func (c NumericCompare) validate(rois map[string]ROI) error {
	switch c.Op {
	case "eq", "ne", "lt", "lte", "gt", "gte":
	default:
		return fmt.Errorf("compare.op must be eq, ne, lt, lte, gt, or gte")
	}
	for _, name := range []string{c.LeftROI, c.RightROI} {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("compare needs left_roi and right_roi")
		}
		// A standalone Step validates structure before its containing recipe
		// supplies declarations and validates both observation types.
		if rois == nil {
			continue
		}
		roi, ok := rois[name]
		if !ok {
			return fmt.Errorf("compare refers to unknown ROI %q", name)
		}
		if roi.Type != "ocr_number" {
			return fmt.Errorf("compare ROI %q must have type ocr_number", name)
		}
	}
	return nil
}

func strictCompareNumber(text string) (*big.Rat, bool) {
	text = strings.TrimSpace(text)
	if len(text) == 0 || len(text) > maxCompareNumberChars || !compareNumberPattern.MatchString(text) {
		return nil, false
	}
	// Exact decimal comparison avoids treating neighboring large integers as
	// equal after float64 rounding. The length bound also bounds parse work.
	return new(big.Rat).SetString(text)
}

func (c NumericCompare) match(readings map[string]string) bool {
	if c.LeftROI == "" || c.RightROI == "" {
		return false
	}
	left, leftOK := strictCompareNumber(readings[c.LeftROI])
	right, rightOK := strictCompareNumber(readings[c.RightROI])
	if !leftOK || !rightOK {
		// Unknown is never evidence for any operator, including not-equal.
		return false
	}
	order := left.Cmp(right)
	switch c.Op {
	case "eq":
		return order == 0
	case "ne":
		return order != 0
	case "lt":
		return order < 0
	case "lte":
		return order <= 0
	case "gt":
		return order > 0
	case "gte":
		return order >= 0
	default:
		return false
	}
}
