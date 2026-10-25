package recipe

import (
	"fmt"
	"reflect"
)

const MaxMacroSteps = 128
const MaxBranchDepth = 4

// StepCase is one positively observed, mutually exclusive continuation. A
// choose step has no implicit else, loop, or fall-through between cases.
type StepCase struct {
	When  Condition `yaml:"when" json:"when"`
	Steps []Step    `yaml:"steps" json:"steps"`
}

// ValidateSteps bounds the entire static tree, including unselected branches.
func ValidateSteps(steps []Step) error {
	count := 0
	var visit func([]Step, int) error
	visit = func(list []Step, depth int) error {
		for _, s := range list {
			count++
			if count > MaxMacroSteps {
				return fmt.Errorf("macro exceeds %d total steps including branches", MaxMacroSteps)
			}
			if s.Action == "choose" {
				if depth >= MaxBranchDepth || len(s.Cases) < 2 || len(s.Cases) > 8 {
					return fmt.Errorf("choose needs 2–8 cases and at most %d nested branches", MaxBranchDepth)
				}
				plain := s
				plain.Action, plain.Cases = "", nil
				if !reflect.DeepEqual(plain, Step{}) {
					return fmt.Errorf("choose takes only cases, without primitive input fields")
				}
				for i, c := range s.Cases {
					if err := c.When.ValidateInputGuard(nil); err != nil {
						return fmt.Errorf("choose case %d: %w", i+1, err)
					}
					if len(c.Steps) == 0 {
						return fmt.Errorf("choose case %d needs steps", i+1)
					}
					if err := visit(c.Steps, depth+1); err != nil {
						return err
					}
				}
				continue
			}
			if len(s.Cases) != 0 {
				return fmt.Errorf("cases require action choose")
			}
			if s.Require != nil {
				if s.Action != "tap_text" && s.Action != "tap_ocr_text" {
					return fmt.Errorf("require is supported only by tap_text/tap_ocr_text")
				}
				if err := s.Require.ValidateInputGuard(nil); err != nil {
					return fmt.Errorf("tap_text require: %w", err)
				}
			}
			if err := s.validatePrimitive(); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(steps, 0)
}

// WalkSteps visits a validated, bounded tree in source order.
func WalkSteps(steps []Step, visit func(Step) error) error {
	if err := ValidateSteps(steps); err != nil {
		return err
	}
	var walk func([]Step) error
	walk = func(list []Step) error {
		for _, s := range list {
			if err := visit(s); err != nil {
				return err
			}
			for _, c := range s.Cases {
				if err := walk(c.Steps); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(steps)
}

func (r Recipe) validateChoiceSteps(c Choice) error {
	mapOnly := r.MapOnlyROIs()
	guard := func(condition Condition) error {
		if err := condition.ValidateInputGuard(r.Perception.ROIs); err != nil {
			return err
		}
		for _, name := range condition.ROIs() {
			roi := r.Perception.ROIs[name]
			if mapOnly[name] || c.Stage != "" && len(roi.Stages) > 0 && !containsName(roi.Stages, c.Stage) {
				return fmt.Errorf("input guard ROI %s is not active in this choice", name)
			}
		}
		return nil
	}
	return WalkSteps(c.Steps, func(s Step) error {
		if err := r.validateStepTarget(s); err != nil {
			return err
		}
		if s.Until != nil {
			if err := s.Until.Validate(r.Perception.ROIs); err != nil {
				return fmt.Errorf("wait_until: %w", err)
			}
		}
		if s.Require != nil {
			if err := guard(*s.Require); err != nil {
				return fmt.Errorf("tap_text require: %w", err)
			}
		}
		for _, branch := range s.Cases {
			if err := guard(branch.When); err != nil {
				return fmt.Errorf("choose: %w", err)
			}
		}
		return nil
	})
}
