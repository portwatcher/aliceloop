package recipe

import "fmt"

func (r Recipe) validateUIRequire(s Stage, screen string) error {
	g := s.UI
	if g.Require == nil {
		return nil
	}
	if err := g.Require.ValidateInputGuard(r.Perception.ROIs); err != nil {
		return fmt.Errorf("ui.require: %w", err)
	}
	mapOnly := r.MapOnlyROIs()
	for _, name := range append(g.Require.ROIs(), screen) {
		roi := r.Perception.ROIs[name]
		if mapOnly[name] || len(roi.Stages) > 0 && !containsName(roi.Stages, s.ID) {
			return fmt.Errorf("ui.require needs current-stage non-map ROI %s", name)
		}
	}
	// Only goals without a local selection method can dispatch unguarded
	// recipe macros. Their multi-step inputs have independent observations,
	// so a UI frame cannot authorize them as if they were one observed tap.
	if len(g.Path) == 0 && g.Selector == nil && g.Focus == nil {
		for _, c := range r.Choices {
			if c.When == nil && (c.Stage == "" || c.Stage == s.ID) {
				return fmt.Errorf("ui.require cannot combine with unguarded UI fallback choice %s", c.ID)
			}
		}
	}
	return nil
}
