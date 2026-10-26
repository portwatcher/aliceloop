package node

import (
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// CompareParams is AliceCompare: a recognition that hits when two current
// numbers, or one number and an exact constant, satisfy Op on the frame
// Maa is judging. Maa's OCR can match text but cannot order numbers; this is
// the only thing the node adds.
//
// Readings must be complete ASCII decimals ([+-]?digits[.digits], at most
// 128 characters). Unknown is never evidence, including for "ne": a missing
// or malformed number misses, so a branch pair (gte / lt) both miss and the
// parent's on_error runs.
//
//	{"left": {"name": "resin", "node": "Read.Resin", "kind": "number"}, "op": "gte", "value": "40"}
type CompareParams struct {
	Left  Reading  `json:"left"`
	Op    string   `json:"op"`
	Right *Reading `json:"right,omitempty"`
	Value string   `json:"value,omitempty"`
}

const compareConstant = "__value"

func (p CompareParams) readings() []Reading {
	out := []Reading{p.Left}
	if p.Right != nil {
		out = append(out, *p.Right)
	}
	return out
}

func (p CompareParams) condition() (recipe.Condition, map[string]recipe.ROI, error) {
	rois, err := validateReadings(p.readings())
	if err != nil {
		return recipe.Condition{}, nil, fmt.Errorf("%s: %w", Compare, err)
	}
	for _, r := range p.readings() {
		if r.Kind != KindNumber {
			return recipe.Condition{}, nil, fmt.Errorf("%s reading %s must be a number", Compare, r.Name)
		}
	}
	right := compareConstant
	if (p.Right == nil) == (strings.TrimSpace(p.Value) == "") {
		return recipe.Condition{}, nil, fmt.Errorf("%s needs exactly one of right or value", Compare)
	}
	if p.Right != nil {
		right = p.Right.Name
	} else {
		rois[compareConstant] = recipe.ROI{Type: "ocr_number"}
	}
	c := recipe.Condition{Compare: &recipe.NumericCompare{LeftROI: p.Left.Name, RightROI: right, Op: p.Op}}
	if err := c.ValidateInputGuard(rois); err != nil {
		return recipe.Condition{}, nil, fmt.Errorf("%s: %w", Compare, err)
	}
	return c, rois, nil
}

func (p CompareParams) Validate() error {
	_, rois, err := p.condition()
	if err != nil {
		return err
	}
	if p.Right == nil {
		// The constant must itself be a complete decimal.
		if _, err := (recipe.Condition{ROI: compareConstant, NotEmpty: true}).EvaluateInputGuard(map[string]string{compareConstant: p.Value}, rois); err != nil {
			return fmt.Errorf("%s value: %w", Compare, err)
		}
	}
	return nil
}

// Hit reports whether the comparison holds on one frame's observations. An
// error means the evidence was unknown; callers treat it as a miss and keep
// the error as detail.
func (p CompareParams) Hit(o Observed) (bool, error) {
	if err := p.Validate(); err != nil {
		return false, err
	}
	c, rois, _ := p.condition()
	values := map[string]string{}
	for k, v := range o.Values {
		values[k] = v
	}
	if p.Right == nil {
		values[compareConstant] = p.Value
	}
	return c.EvaluateInputGuard(values, rois)
}
