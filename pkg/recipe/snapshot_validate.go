package recipe

import "fmt"

func (r Recipe) validateNumericStages() error {
	positions := map[string]int{}
	for i, stage := range r.Stages {
		positions[stage.ID] = i
	}
	mapOnly := r.MapOnlyROIs()
	activeNumber := func(name, stage string) error {
		roi, exists := r.Perception.ROIs[name]
		if !exists || roi.Type != "ocr_number" || mapOnly[name] {
			return fmt.Errorf("numeric stage %s requires a declared non-map ocr_number ROI %s", stage, name)
		}
		if len(roi.Stages) > 0 && !containsName(roi.Stages, stage) {
			return fmt.Errorf("numeric stage %s ROI %s is not active in this stage", stage, name)
		}
		return nil
	}
	for i, stage := range r.Stages {
		if len(stage.Snapshot) == 0 && len(stage.VerifyDelta) == 0 {
			continue
		}
		if stage.Until == nil || len(stage.Snapshot) > 16 || len(stage.VerifyDelta) > 16 {
			return fmt.Errorf("numeric stage %s needs until and at most 16 snapshot readings / delta checks", stage.ID)
		}
		seen := map[string]bool{}
		for _, name := range stage.Snapshot {
			if seen[name] {
				return fmt.Errorf("numeric stage %s repeats snapshot ROI %s", stage.ID, name)
			}
			seen[name] = true
			if err := activeNumber(name, stage.ID); err != nil {
				return err
			}
		}
		for _, check := range stage.VerifyDelta {
			source, exists := positions[check.Snapshot]
			if !exists || source >= i {
				return fmt.Errorf("numeric stage %s delta snapshot must name an earlier stage", stage.ID)
			}
			if err := check.Equals.validate(); err != nil {
				return fmt.Errorf("numeric stage %s: %w", stage.ID, err)
			}
			if err := activeNumber(check.ROI, stage.ID); err != nil {
				return err
			}
			for _, name := range []string{check.ROI, check.Equals.AmountROI, check.Equals.FactorROI} {
				if name != "" && !containsName(r.Stages[source].Snapshot, name) {
					return fmt.Errorf("numeric stage %s ROI %s is absent from snapshot %s", stage.ID, name, check.Snapshot)
				}
			}
		}
		for _, choice := range r.Choices {
			if choice.Complete && choice.Stage == stage.ID {
				return fmt.Errorf("numeric stage %s cannot be bypassed by a complete choice", stage.ID)
			}
		}
	}
	return nil
}

func containsName(names []string, name string) bool {
	for _, candidate := range names {
		if candidate == name {
			return true
		}
	}
	return false
}
