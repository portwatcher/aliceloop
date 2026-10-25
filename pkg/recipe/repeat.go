package recipe

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// StageRepeat repeats one contiguous stage group after its last stage has
// observed completion. MaxIterations includes the group's first pass.
type StageRepeat struct {
	From          string     `yaml:"from" json:"from"`
	While         Condition  `yaml:"while" json:"while"`
	MaxIterations int        `yaml:"max_iterations" json:"max_iterations"`
	SkipWhen      *Condition `yaml:"skip_when,omitempty" json:"skip_when,omitempty"`
}

func (r Recipe) validateStageRepeats() error {
	positions := map[string]int{}
	for i, s := range r.Stages {
		positions[s.ID] = i
	}
	lastEnd := -1
	mapOnly := r.MapOnlyROIs()
	for end, s := range r.Stages {
		p := s.Repeat
		if p == nil {
			continue
		}
		start, ok := positions[p.From]
		if !ok || start >= end || start <= lastEnd {
			return fmt.Errorf("stage %s repeat.from must name an earlier stage in a non-overlapping, non-nested group", s.ID)
		}
		lastEnd = end
		if err := r.validateGroupSkip(start, end); err != nil {
			return err
		}
		if p.MaxIterations < 1 || p.MaxIterations > 100 {
			return fmt.Errorf("stage %s repeat.max_iterations must be 1–100 including the first pass", s.ID)
		}
		if s.Until == nil {
			return fmt.Errorf("stage %s repeat needs an observed until condition", s.ID)
		}
		if err := p.While.Validate(r.Perception.ROIs); err != nil {
			return fmt.Errorf("stage %s repeat.while: %w", s.ID, err)
		}
		if err := validateRepeatCondition(p.While, r.Perception.ROIs); err != nil {
			return fmt.Errorf("stage %s repeat.while: %w", s.ID, err)
		}
		for _, name := range p.While.ROIs() {
			roi := r.Perception.ROIs[name]
			if mapOnly[name] {
				return fmt.Errorf("stage %s repeat.while cannot read map-only ROI %s", s.ID, name)
			}
			if len(roi.Stages) > 0 {
				active := false
				for _, id := range roi.Stages {
					active = active || id == s.ID
				}
				if !active {
					return fmt.Errorf("stage %s repeat.while ROI %s is not active in this stage", s.ID, name)
				}
			}
		}
		for _, c := range r.Choices {
			if c.Complete && c.Stage == s.ID {
				return fmt.Errorf("stage %s repeat cannot be bypassed by a complete choice", s.ID)
			}
		}
	}
	return nil
}

func validateRepeatCondition(c Condition, rois map[string]ROI) error {
	if c.LastAction != "" || c.ROI == StuckReading || c.Empty || len(c.ROIs()) == 0 {
		return fmt.Errorf("only current declared observations may control repetition; no history, synthetic or empty predicates")
	}
	for _, name := range c.ROIs() {
		if name == StuckReading {
			return fmt.Errorf("synthetic stuck readings cannot control repetition")
		}
	}
	if c.ROI != "" && (c.Min != nil || c.Max != nil) && rois[c.ROI].Type != "ocr_number" {
		return fmt.Errorf("numeric repeat predicates require an ocr_number ROI")
	}
	for _, children := range [][]Condition{c.All, c.Any} {
		for _, child := range children {
			if err := validateRepeatCondition(child, rois); err != nil {
				return err
			}
		}
	}
	return nil
}

// Evaluate distinguishes an observed false condition from missing/invalid
// evidence. Every referenced ROI must belong to this single fresh frame;
// numeric readings are complete signed decimals, never extracted substrings.
func (p StageRepeat) Evaluate(readings map[string]string, rois map[string]ROI) (bool, error) {
	if err := p.While.Validate(rois); err != nil {
		return false, err
	}
	if err := validateRepeatCondition(p.While, rois); err != nil {
		return false, err
	}
	for _, name := range p.While.ROIs() {
		text, found := readings[name]
		if !found || strings.TrimSpace(text) == "" {
			return false, fmt.Errorf("repeat observation %s is missing", name)
		}
		if rois[name].Type == "ocr_number" {
			if _, ok := strictCompareNumber(text); !ok {
				return false, fmt.Errorf("repeat observation %s is not one complete decimal number", name)
			}
		}
	}
	return matchRepeatCondition(p.While, readings), nil
}

func matchRepeatCondition(c Condition, readings map[string]string) bool {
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
		if !matchRepeatCondition(child, readings) {
			return false
		}
	}
	if len(c.Any) > 0 {
		for _, child := range c.Any {
			if matchRepeatCondition(child, readings) {
				return true
			}
		}
		return false
	}
	return true
}
