package cond

import (
	"fmt"
	"math/big"
	"strings"
)

// NumericSnapshot stores exact observed decimals, not parsed floating-point
// approximations. Iteration is zero outside a repeated group and otherwise
// identifies the source group's pass in the same progress checkpoint.
type NumericSnapshot struct {
	Values    map[string]string `json:"values"`
	Iteration int               `json:"iteration,omitempty"`
}

// NumericDelta checks current(ROI)-snapshot(ROI) against a bounded expected
// change. It is a mandatory stage verification, not a choice-selection hint.
type NumericDelta struct {
	Snapshot string        `json:"snapshot"`
	ROI      string        `json:"roi"`
	Equals   NumericChange `json:"equals"`
	// Drift is the most the actual change may exceed the expected one, for a
	// resource that regenerates on a timer between the snapshot and the check
	// (ZZZ battery: 1 per 6 min; 2026-10-30 05:12: 23 → 104 for a coffee of
	// 80). It never excuses a shortfall; empty means exact.
	Drift string `json:"drift,omitempty"`
}

// NumericChange is either one exact decimal literal or a captured amount,
// optionally multiplied by another captured amount. Sign defaults to +1.
// There is deliberately no expression evaluator or current-frame operand.
type NumericChange struct {
	Value     *string `json:"value,omitempty"`
	AmountROI string  `json:"amount_roi,omitempty"`
	FactorROI string  `json:"factor_roi,omitempty"`
	Sign      int     `json:"sign,omitempty"`
}

type DeltaEvidence struct {
	Snapshot string `json:"snapshot"`
	ROI      string `json:"roi"`
	Before   string `json:"before"`
	After    string `json:"after"`
	Actual   string `json:"actual_delta"`
	Expected string `json:"expected_delta"`
	Drift    string `json:"drift,omitempty"`
}

// CaptureNumbers accepts only one whole, bounded decimal per declared name.
// A failed capture returns no partial state, so missing OCR cannot silently
// replace the baseline from before an externally visible action.
func CaptureNumbers(names []string, readings map[string]string, iteration int) (NumericSnapshot, error) {
	if len(names) == 0 || len(names) > 16 || iteration < 0 || iteration > 100 {
		return NumericSnapshot{}, fmt.Errorf("numeric snapshot needs 1–16 readings and a valid iteration")
	}
	values := make(map[string]string, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return NumericSnapshot{}, fmt.Errorf("numeric snapshot has an empty ROI name")
		}
		if _, duplicate := values[name]; duplicate {
			return NumericSnapshot{}, fmt.Errorf("numeric snapshot repeats ROI %s", name)
		}
		text := strings.TrimSpace(readings[name])
		if _, ok := strictCompareNumber(text); !ok {
			return NumericSnapshot{}, fmt.Errorf("snapshot observation %s is not one complete decimal number", name)
		}
		values[name] = text
	}
	return NumericSnapshot{Values: values, Iteration: iteration}, nil
}

func (c NumericChange) validate() error {
	if c.Value != nil {
		if c.AmountROI != "" || c.FactorROI != "" || c.Sign != 0 {
			return fmt.Errorf("delta equals.value cannot be combined with captured operands or sign")
		}
		if _, ok := strictCompareNumber(*c.Value); !ok {
			return fmt.Errorf("delta equals.value must be one complete decimal string")
		}
		return nil
	}
	if strings.TrimSpace(c.AmountROI) == "" || c.Sign < -1 || c.Sign > 1 {
		return fmt.Errorf("delta equals needs amount_roi and optional sign -1 or 1")
	}
	if c.FactorROI != "" && strings.TrimSpace(c.FactorROI) == "" {
		return fmt.Errorf("delta factor_roi must not be blank")
	}
	return nil
}

func (c NumericChange) number(values map[string]string) (*big.Rat, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	if c.Value != nil {
		v, _ := strictCompareNumber(*c.Value)
		return v, nil
	}
	amount, ok := strictCompareNumber(values[c.AmountROI])
	if !ok {
		return nil, fmt.Errorf("delta snapshot operand %s is missing or invalid", c.AmountROI)
	}
	if c.FactorROI != "" {
		factor, ok := strictCompareNumber(values[c.FactorROI])
		if !ok {
			return nil, fmt.Errorf("delta snapshot factor %s is missing or invalid", c.FactorROI)
		}
		amount.Mul(amount, factor)
	}
	if c.Sign == -1 {
		amount.Neg(amount)
	}
	return amount, nil
}

// Verify returns evidence even for a numeric mismatch. Unknown operands are
// errors, including when the expected change is zero; no first-number parsing
// or approximate tolerance can turn incomplete evidence into success.
func (d NumericDelta) Verify(readings map[string]string, snapshot NumericSnapshot) (DeltaEvidence, error) {
	evidence := DeltaEvidence{Snapshot: d.Snapshot, ROI: d.ROI,
		Before: snapshot.Values[d.ROI], After: strings.TrimSpace(readings[d.ROI])}
	before, oldOK := strictCompareNumber(evidence.Before)
	after, newOK := strictCompareNumber(evidence.After)
	if !oldOK || !newOK {
		return evidence, fmt.Errorf("delta %s needs valid before and current numbers", d.ROI)
	}
	expected, err := d.Equals.number(snapshot.Values)
	if err != nil {
		return evidence, err
	}
	drift := new(big.Rat)
	if strings.TrimSpace(d.Drift) != "" {
		v, ok := strictCompareNumber(d.Drift)
		if !ok || v.Sign() < 0 {
			return evidence, fmt.Errorf("delta %s drift must be one nonnegative decimal string", d.ROI)
		}
		drift, evidence.Drift = v, v.RatString()
	}
	actual := new(big.Rat).Sub(after, before)
	evidence.Actual, evidence.Expected = actual.RatString(), expected.RatString()
	extra := new(big.Rat).Sub(actual, expected)
	if extra.Sign() < 0 || extra.Cmp(drift) > 0 {
		return evidence, fmt.Errorf("delta %s mismatch: before=%s after=%s change=%s expected=%s drift=%s", d.ROI, evidence.Before, evidence.After, evidence.Actual, evidence.Expected, drift.RatString())
	}
	return evidence, nil
}
