package loop

import "github.com/portwatcher/aliceloop/pkg/recipe"

// independentHUDMarker deliberately excludes all verification operands. An
// unreadable marker can never turn an empty predicate into arrival, supply a
// numeric baseline, hide an explicit safety check, or decide a repeat boundary.
func (e *Engine) independentHUDMarker(name string) bool {
	r := e.Recipe
	if e.stageIndex >= len(r.Stages) {
		return false
	}
	s := r.Stages[e.stageIndex]
	h := r.EffectiveHUDMarker(s.Navigate)
	if h == nil || h.Marker != name {
		return false
	}
	if s.Navigate == nil || s.Navigate.Target != recipe.TargetHUDMarker || s.Until == nil || conditionUsesROI(s.Until, name) || conditionUsesROI(r.Goal, name) {
		return false
	}
	if name == "exception" || name == "center_prompt" {
		return false
	}
	for _, a := range e.screenPolicy().Anomalies {
		if conditionUsesROI(&a.When, name) {
			return false
		}
	}
	for _, roi := range s.Snapshot {
		if roi == name {
			return false
		}
	}
	for _, delta := range s.VerifyDelta {
		if delta.ROI == name || delta.Equals.AmountROI == name || delta.Equals.FactorROI == name {
			return false
		}
	}
	for _, stage := range r.Stages {
		p := stage.Repeat
		if p == nil {
			continue
		}
		if stage.ID == s.ID && conditionUsesROI(&p.While, name) || p.From == s.ID && conditionUsesROI(p.SkipWhen, name) {
			return false
		}
	}
	return true
}

func conditionUsesROI(c *recipe.Condition, name string) bool {
	if c == nil {
		return false
	}
	if c.ROI == name || c.Compare != nil && (c.Compare.LeftROI == name || c.Compare.RightROI == name) {
		return true
	}
	for _, child := range c.All {
		if conditionUsesROI(&child, name) {
			return true
		}
	}
	for _, child := range c.Any {
		if conditionUsesROI(&child, name) {
			return true
		}
	}
	return false
}
