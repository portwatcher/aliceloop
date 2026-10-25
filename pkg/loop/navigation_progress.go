package loop

import (
	"math"

	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Navigation progress comes from accepted spatial observations, never OCR
// speckles, capture counters, tracking ages or actuator-calibration metadata.
type navigationProgress struct {
	active, valid, hud bool
	leg                string
	threshold          float64
	view               nav.View
}

func (e *Engine) navigationProgress() navigationProgress {
	n := e.nav
	if n == nil {
		return navigationProgress{}
	}
	key, _, active := n.active(e.stageIndex)
	if !active || n.leg != key {
		return navigationProgress{}
	}
	v := n.view
	hud := n.target() == recipe.TargetHUDMarker
	valid := n.observed && !v.Noisy && v.PositionKnown
	if hud {
		valid = n.observed && !v.Noisy && v.Status.BearingKnown
	}
	return navigationProgress{active: true, valid: valid, hud: hud, leg: key,
		threshold: math.Max(.01, n.trackerConfig(n.goal).StuckThreshold), view: v}
}

func navigationChanged(before, after navigationProgress) bool {
	if !after.valid || !before.active || before.leg != after.leg {
		return false
	}
	if !before.valid {
		// The first reliable fix supplies evidence once. Later missing fixes
		// do not erase that baseline and cannot repeatedly claim discovery.
		return true
	}
	a, b := before.view, after.view
	if after.hud {
		return math.Abs(nav.NormalizeDegrees(b.AngleError-a.AngleError)) >= 2 ||
			math.Abs(b.Pitch-a.Pitch) >= 2 ||
			a.DistanceKnown && b.DistanceKnown && math.Abs(b.Distance-a.Distance) >= after.threshold
	}
	return nav.Distance(a.Position, b.Position) >= after.threshold ||
		a.HeadingKnown && b.HeadingKnown && math.Abs(nav.NormalizeDegrees(b.Heading-a.Heading)) >= 2
}

func (s *escalationState) rememberNavigationProgress() {
	if !s.currentNavigation.active {
		s.lastExecNavigation = navigationProgress{}
		return
	}
	if s.currentNavigation.valid && (s.noChange == 0 || !s.lastExecNavigation.valid) {
		s.lastExecNavigation = s.currentNavigation
	} else if !s.lastExecNavigation.active {
		s.lastExecNavigation = s.currentNavigation
	}
}
