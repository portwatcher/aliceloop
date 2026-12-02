package recipe

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// SelfCalibrate makes `run` measure the camera's mouse gain on the spot
// before the first entry (pkg/selfcal): one whole circle of the camera,
// compared with its first frame, and the pitch's direction. The result
// confirms or updates the machine's calibration profile (pkg/calib),
// whose values then take the place of the recipe's. A recipe whose nodes
// never turn the camera has no use for it.
type SelfCalibrate struct {
	// When is a condition node that holds on a calm view of the world: the
	// HUD up, nothing selected, no menu or dialogue. The run calibrates only
	// when it hits, before and after the turns.
	When string `json:"when"`
	// Mask lists boxes [x, y, w, h] in client_size pixels that do not turn
	// with the scene: the HUD, the chat, the minimap, the character.
	Mask [][4]int `json:"mask,omitempty"`
	// The recipe's own values, used when the machine has no profile: the
	// gains (the pitch follows the measured yaw by their ratio) and the
	// field of view, which together guard against a closure after half a
	// turn (a hall symmetric front to back). At least one of the yaw gain
	// and the field of view.
	YawPxPerDegree   float64 `json:"yaw_px_per_degree,omitempty"`
	PitchPxPerDegree float64 `json:"pitch_px_per_degree,omitempty"`
	HFOVDeg          float64 `json:"hfov_deg,omitempty"`
}

// MaxSelfCalMasks bounds the mask list.
const MaxSelfCalMasks = 32

// MaskRects is the mask as rectangles.
func (s SelfCalibrate) MaskRects() []image.Rectangle {
	out := make([]image.Rectangle, len(s.Mask))
	for i, m := range s.Mask {
		out[i] = image.Rect(m[0], m[1], m[0]+m[2], m[1]+m[3])
	}
	return out
}

func (b Recipe) validateSelfCalibrate(idx map[string]*Node) error {
	s := b.SelfCalibrate
	if s == nil {
		return nil
	}
	if err := conditionNode(idx, s.When); err != nil {
		return fmt.Errorf("self_calibrate.when: %w", err)
	}
	gain := func(v float64) bool { return v == 0 || v > 0.05 && v < 1000 }
	switch {
	case !gain(s.YawPxPerDegree) || !gain(s.PitchPxPerDegree) || math.IsNaN(s.YawPxPerDegree+s.PitchPxPerDegree):
		return errors.New("self_calibrate: the gains must be 0 (unknown) or 0.05–1000 pixels a degree")
	case s.HFOVDeg != 0 && (s.HFOVDeg < 20 || s.HFOVDeg > 150) || math.IsNaN(s.HFOVDeg):
		return errors.New("self_calibrate.hfov_deg must be 0 (unknown) or 20–150")
	case s.YawPxPerDegree == 0 && s.HFOVDeg == 0:
		return errors.New("self_calibrate needs yaw_px_per_degree or hfov_deg: without either, half a turn cannot be told from a whole one")
	case len(s.Mask) > MaxSelfCalMasks:
		return fmt.Errorf("self_calibrate.mask: at most %d boxes", MaxSelfCalMasks)
	}
	for i, m := range s.Mask {
		if m[0] < 0 || m[1] < 0 || m[2] <= 0 || m[3] <= 0 {
			return fmt.Errorf("self_calibrate.mask[%d]: x and y from 0, w and h above 0", i)
		}
		if len(b.ClientSize) == 2 && (m[0]+m[2] > b.ClientSize[0] || m[1]+m[3] > b.ClientSize[1]) {
			return fmt.Errorf("self_calibrate.mask[%d] reaches beyond the client size %dx%d", i, b.ClientSize[0], b.ClientSize[1])
		}
	}
	return nil
}
