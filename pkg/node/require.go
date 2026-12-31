package node

import (
	"errors"
	"fmt"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

// ErrNotAuthorized means the guard was evaluated on complete current
// evidence and is false. ErrUnknown means the evidence was incomplete. Both
// fail the action, so the node continues with on_error; neither sends input.
var (
	ErrNotAuthorized = errors.New("require guard is false on the current frame")
	ErrUnknown       = errors.New("require guard evidence is missing or invalid")
)

// RequireParams is AliceRequire: one input authorized and located on a
// single fresh capture taken immediately before it. Maa's own Click acts on
// the box its recognition found before pre_delay; irreversible inputs
// (spending, confirming) use this instead so the authorization and the
// target cannot come from different frames.
//
//	{"readings": [{"name": "page", "node": "Read.Page", "kind": "text"},
//	              {"name": "teleport", "node": "Find.Teleport", "kind": "text"}],
//	 "when": {"all": [{"roi": "page", "contains": "秘境"}, {"roi": "teleport", "equals": "传送"}]},
//	 "click": "teleport", "avoid": ["补充树脂"]}
type RequireParams struct {
	Readings []Reading `json:"readings"`
	// When must hold positive current evidence on every satisfying path
	// (cond.Condition.ValidateInputGuard): no history, no empty or
	// negative-only predicates; numbers are complete decimals.
	When cond.Condition `json:"when"`
	// Click names a reading whose single box on the same frame is clicked.
	Click string `json:"click,omitempty"`
	// ClickOffset moves the click from that box's center by a fixed distance
	// on the same frame: a control in the row of a label, where the control's
	// own picture repeats on every row and cannot say which row it is in
	// (the pin beside a domain's name in the handbook, 2027-01-01). The moved
	// box must lie on the frame and is checked against Avoid like the target.
	ClickOffset *MoveParams `json:"click_offset,omitempty"`
	// Key is a controller key code tapped instead of a click.
	Key *int `json:"key,omitempty"`
	// HoldMS holds Key for this long (1–MaxHoldMS) instead of tapping it: a
	// finite hold such as walking forward or a charged attack. The release
	// is part of the same input; nothing is observed while the key is down.
	HoldMS *int `json:"hold_ms,omitempty"`
	// Move sends a relative mouse movement instead of a click or key: a
	// camera turn in a 3D game, bounded by MaxMoveDelta per axis.
	Move *MoveParams `json:"move,omitempty"`
	// Macro sends a short timed sequence of key presses and released-key
	// waits as one input (a combat rotation at the game's own rhythm). Alone
	// it is blind like a held key: nothing is observed until it ends. With
	// Watch, Repeat or an observed step the session captures while it runs.
	Macro []MacroStep `json:"macro,omitempty"`
	// Watch lists recognition nodes observed on fresh frames while the macro
	// runs and between its repeats: a hit stops it, or taps the item's key.
	Watch []WatchItem `json:"watch,omitempty"`
	// Repeat runs the macro this many times (1–MaxMacroRepeat; 0 is once),
	// a fresh frame observed between runs, so a fight's rotations follow one
	// another without a pipeline round between them.
	Repeat int `json:"repeat,omitempty"`
	// RecordMS saves a frame that often while an observed macro runs, as
	// calibration evidence of what the watch nodes saw and missed (the ZZZ
	// parry flash was never among the reflex frames, 2026-10-31); at most
	// MaxRecordFrames per macro, about 1 MB each. 0 saves none.
	RecordMS int `json:"record_ms,omitempty"`
	// Avoid lists labels the click target must never contain.
	Avoid []string `json:"avoid,omitempty"`
	// Rescans is how many further fresh frames the action captures, RescanDelay
	// apart, when the guard is unknown or false on the frame it took: a
	// single OCR read can miss a label the step's own recognition just saw
	// (下一步 and 查看经营状况 on 2026-10-30), and a value can be mid-animation.
	// nil is DefaultRescans; 0 fails on the first frame; at most MaxRescans.
	// Every frame is judged whole: the input still needs all its evidence
	// on one capture.
	Rescans *int `json:"rescans,omitempty"`
}

// Rescan bounds of AliceRequire, AliceSnapshot and AliceVerifyDelta.
const (
	DefaultRescans = 2
	MaxRescans     = 10
)

// RescanCount is the number of further frames p allows.
func (p RequireParams) RescanCount() int { return rescanCount(p.Rescans) }

func rescanCount(p *int) int {
	if p == nil {
		return DefaultRescans
	}
	return *p
}

func validateRescans(p *int) error {
	if p != nil && (*p < 0 || *p > MaxRescans) {
		return fmt.Errorf("rescans must be 0–%d", MaxRescans)
	}
	return nil
}

// MoveParams is a relative mouse movement in device units.
type MoveParams struct {
	DX int `json:"dx"`
	DY int `json:"dy"`
}

// Input is the one authorized input.
type Input struct {
	Click  *Box        `json:"click,omitempty"`
	Key    *int        `json:"key,omitempty"`
	HoldMS *int        `json:"hold_ms,omitempty"`
	Move   *MoveParams `json:"move,omitempty"`
	Macro  []MacroStep `json:"macro,omitempty"`
	Watch  []WatchItem `json:"watch,omitempty"`
	Repeat int         `json:"repeat,omitempty"`
	// RecordMS is RequireParams.RecordMS.
	RecordMS int `json:"record_ms,omitempty"`
}

// MaxHoldMS bounds one held key of AliceRequire; MaxMoveDelta bounds one
// relative mouse movement per axis.
const (
	MaxHoldMS    = 10000
	MaxMoveDelta = 4000
)

func (p RequireParams) Validate() error {
	rois, err := validateReadings(p.Readings)
	if err != nil {
		return fmt.Errorf("%s: %w", Require, err)
	}
	if err := p.When.ValidateInputGuard(rois); err != nil {
		return fmt.Errorf("%s: %w", Require, err)
	}
	inputs := 0
	for _, present := range []bool{p.Click != "", p.Key != nil, p.Move != nil, len(p.Macro) > 0} {
		if present {
			inputs++
		}
	}
	if inputs != 1 {
		return fmt.Errorf("%s needs exactly one of click, key, move or macro", Require)
	}
	if p.Move != nil && (abs(p.Move.DX) > MaxMoveDelta || abs(p.Move.DY) > MaxMoveDelta || (p.Move.DX == 0 && p.Move.DY == 0)) {
		return fmt.Errorf("%s move needs a nonzero delta within ±%d per axis", Require, MaxMoveDelta)
	}
	if len(p.Macro) > 0 {
		if _, err := ValidateMacro(p.Macro); err != nil {
			return fmt.Errorf("%s: %w", Require, err)
		}
		if err := ValidateWatch(p.Watch); err != nil {
			return fmt.Errorf("%s: %w", Require, err)
		}
		if p.Repeat < 0 || p.Repeat > MaxMacroRepeat {
			return fmt.Errorf("%s repeat must be 0–%d", Require, MaxMacroRepeat)
		}
		if p.RecordMS != 0 && (p.RecordMS < MinRecordMS || p.RecordMS > MaxHoldMS) {
			return fmt.Errorf("%s record_ms must be 0 or %d–%d", Require, MinRecordMS, MaxHoldMS)
		}
	} else if len(p.Watch) > 0 || p.Repeat != 0 || p.RecordMS != 0 {
		return fmt.Errorf("%s watch, repeat and record_ms need a macro", Require)
	}
	if p.Click != "" {
		if _, ok := rois[p.Click]; !ok {
			return fmt.Errorf("%s click refers to unknown reading %s", Require, p.Click)
		}
	}
	if d := p.ClickOffset; d != nil && (p.Click == "" || abs(d.DX) > MaxMoveDelta || abs(d.DY) > MaxMoveDelta || (d.DX == 0 && d.DY == 0)) {
		return fmt.Errorf("%s click_offset needs a click and a nonzero offset within ±%d per axis", Require, MaxMoveDelta)
	}
	if p.Key != nil && *p.Key < 0 {
		return fmt.Errorf("%s key code must be nonnegative", Require)
	}
	if p.HoldMS != nil && (p.Key == nil || *p.HoldMS < 1 || *p.HoldMS > MaxHoldMS) {
		return fmt.Errorf("%s hold_ms needs a key and 1–%d ms", Require, MaxHoldMS)
	}
	for _, a := range p.Avoid {
		if strings.TrimSpace(a) == "" {
			return fmt.Errorf("%s avoid entries must not be blank", Require)
		}
	}
	if err := validateRescans(p.Rescans); err != nil {
		return fmt.Errorf("%s: %w", Require, err)
	}
	return nil
}

// CheckOnFrame refuses a click whose center an offset moved off a frame of
// the given size: the evidence does not cover that point.
func (in Input) CheckOnFrame(width, height int) error {
	if in.Click == nil {
		return nil
	}
	if x, y := in.Click.Center(); x < 0 || y < 0 || x >= width || y >= height {
		return fmt.Errorf("%w: click point (%d,%d) is outside the %dx%d frame", ErrUnknown, x, y, width, height)
	}
	return nil
}

func (p RequireParams) rois() map[string]cond.ROI {
	rois, _ := validateReadings(p.Readings)
	return rois
}

// Authorize evaluates the guard and locates the input on one frame's
// observations. A click target must be exactly one box, and neither its text
// nor any reading's text inside it may contain an avoided label.
func (p RequireParams) Authorize(o Observed) (Input, error) {
	if err := p.Validate(); err != nil {
		return Input{}, err
	}
	ok, err := p.When.EvaluateInputGuard(o.Values, p.rois())
	if err != nil {
		return Input{}, fmt.Errorf("%w: %v", ErrUnknown, err)
	}
	if !ok {
		return Input{}, ErrNotAuthorized
	}
	if p.Key != nil {
		k := *p.Key
		in := Input{Key: &k}
		if p.HoldMS != nil {
			ms := *p.HoldMS
			in.HoldMS = &ms
		}
		return in, nil
	}
	if p.Move != nil {
		m := *p.Move
		return Input{Move: &m}, nil
	}
	if len(p.Macro) > 0 {
		return Input{Macro: append([]MacroStep(nil), p.Macro...), Watch: append([]WatchItem(nil), p.Watch...), Repeat: p.Repeat, RecordMS: p.RecordMS}, nil
	}
	boxes := o.Observations[p.Click].Boxes
	if len(boxes) != 1 {
		return Input{}, fmt.Errorf("%w: click target %s has %d boxes, need exactly one", ErrUnknown, p.Click, len(boxes))
	}
	target := boxes[0]
	if target.W <= 0 || target.H <= 0 {
		return Input{}, fmt.Errorf("%w: click target %s has an empty box", ErrUnknown, p.Click)
	}
	if label := avoided(target.Text, p.Avoid); label != "" {
		return Input{}, fmt.Errorf("%w: click target %q contains avoided label %q", ErrNotAuthorized, target.Text, label)
	}
	if d := p.ClickOffset; d != nil {
		target = Box{X: target.X + d.DX, Y: target.Y + d.DY, W: target.W, H: target.H}
	}
	for _, obs := range o.Observations {
		for _, b := range obs.Boxes {
			if label := avoided(b.Text, p.Avoid); label != "" && overlaps(b, target) {
				return Input{}, fmt.Errorf("%w: avoided label %q overlaps the click target", ErrNotAuthorized, label)
			}
		}
	}
	return Input{Click: &target}, nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func avoided(text string, avoid []string) string {
	lower := strings.ToLower(text)
	for _, a := range avoid {
		if strings.Contains(lower, strings.ToLower(strings.TrimSpace(a))) {
			return a
		}
	}
	return ""
}

func overlaps(a, b Box) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}
