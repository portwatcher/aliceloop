package recipe

import (
	"fmt"
	"strings"
)

// GroupEntry records the first observed admission decision, including false.
// A resumed, partially executed first stage must not reconsider a fresh skip.
type GroupEntry struct {
	From      string            `json:"from"`
	Iteration int               `json:"iteration"`
	Skipped   bool              `json:"skipped"`
	Readings  map[string]string `json:"readings"`
}

func validateSkipCondition(c Condition, rois map[string]ROI) error {
	if err := c.Validate(rois); err != nil {
		return err
	}
	if err := validateRepeatCondition(c, rois); err != nil {
		return err
	}
	if c.NotContains != "" || c.Equals != "" && strings.TrimSpace(c.Equals) == "" || c.Contains != "" && strings.TrimSpace(c.Contains) == "" {
		return fmt.Errorf("skip_when requires positive observed predicates, not absence or blank text")
	}
	for _, children := range [][]Condition{c.All, c.Any} {
		for _, child := range children {
			if err := validateSkipCondition(child, rois); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r Recipe) validateGroupSkip(start, end int) error {
	p := r.Stages[end].Repeat
	if p.SkipWhen == nil {
		return nil
	}
	if err := validateSkipCondition(*p.SkipWhen, r.Perception.ROIs); err != nil {
		return fmt.Errorf("stage %s repeat.skip_when: %w", r.Stages[end].ID, err)
	}
	if len(p.SkipWhen.ROIs()) > 16 {
		return fmt.Errorf("repeat.skip_when supports at most 16 observations")
	}
	mapOnly := r.MapOnlyROIs()
	for _, name := range p.SkipWhen.ROIs() {
		roi := r.Perception.ROIs[name]
		if mapOnly[name] || len(roi.Stages) > 0 && !containsName(roi.Stages, p.From) {
			return fmt.Errorf("repeat.skip_when ROI %s must be a non-map observation active at %s", name, p.From)
		}
	}
	// A skipped source cannot supply a fabricated baseline to another group.
	sources := map[string]bool{}
	for i := start; i <= end; i++ {
		sources[r.Stages[i].ID] = true
	}
	for i, stage := range r.Stages {
		if i >= start && i <= end {
			continue
		}
		for _, check := range stage.VerifyDelta {
			if sources[check.Snapshot] {
				return fmt.Errorf("stage %s cannot depend on snapshot %s inside a skippable group", stage.ID, check.Snapshot)
			}
		}
	}
	return nil
}

// EvaluateSkip distinguishes observed false from unknown, with the same
// complete-number and same-frame evidence requirements as repeat.while.
func (p StageRepeat) EvaluateSkip(readings map[string]string, rois map[string]ROI) (bool, error) {
	if p.SkipWhen == nil {
		return false, fmt.Errorf("group has no skip_when")
	}
	if err := validateSkipCondition(*p.SkipWhen, rois); err != nil {
		return false, err
	}
	if len(p.SkipWhen.ROIs()) > 16 {
		return false, fmt.Errorf("skip evidence exceeds 16 observations")
	}
	for _, name := range p.SkipWhen.ROIs() {
		if len(readings[name]) > 65536 {
			return false, fmt.Errorf("skip observation %s exceeds 65536 bytes", name)
		}
	}
	return (StageRepeat{While: *p.SkipWhen}).Evaluate(readings, rois)
}
