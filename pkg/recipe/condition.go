package recipe

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var firstNumberPattern = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

// StuckReading is a synthetic observation name. It reads "stuck" while the
// blackboard's stuck detector is active and is empty otherwise, so reflexes
// can guard on it without declaring an ROI.
const StuckReading = "is_stuck"

// Condition evaluates deterministic triggers against current ROI readings and action history.
type Condition struct {
	ROI         string          `yaml:"roi,omitempty" json:"roi,omitempty"`
	Contains    string          `yaml:"contains,omitempty" json:"contains,omitempty"`
	NotContains string          `yaml:"not_contains,omitempty" json:"not_contains,omitempty"`
	Equals      string          `yaml:"equals,omitempty" json:"equals,omitempty"`
	Matches     string          `yaml:"matches,omitempty" json:"matches,omitempty"`
	NotEmpty    bool            `yaml:"not_empty,omitempty" json:"not_empty,omitempty"`
	Empty       bool            `yaml:"empty,omitempty" json:"empty,omitempty"`
	Min         *float64        `yaml:"min,omitempty" json:"min,omitempty"`
	Max         *float64        `yaml:"max,omitempty" json:"max,omitempty"`
	LastAction  string          `yaml:"last_action,omitempty" json:"last_action,omitempty"`
	Compare     *NumericCompare `yaml:"compare,omitempty" json:"compare,omitempty"`
	All         []Condition     `yaml:"all,omitempty" json:"all,omitempty"`
	Any         []Condition     `yaml:"any,omitempty" json:"any,omitempty"`
}

func (c Condition) Validate(rois map[string]ROI) error {
	if rois == nil {
		rois = map[string]ROI{}
	}
	return c.validateDepth(rois, 0)
}

func (c Condition) validateDepth(rois map[string]ROI, depth int) error {
	if depth > 8 {
		return fmt.Errorf("condition nesting exceeds limit")
	}
	hasROI := strings.TrimSpace(c.ROI) != ""
	hasPred := c.Contains != "" || c.NotContains != "" || c.Equals != "" || c.Matches != "" || c.NotEmpty || c.Empty || c.Min != nil || c.Max != nil
	if hasPred && !hasROI {
		return fmt.Errorf("condition predicate requires roi")
	}
	if c.Matches != "" {
		if utf8.RuneCountInString(c.Matches) > 256 {
			return fmt.Errorf("condition matches exceeds 256 characters")
		}
		if _, err := regexp.Compile(c.Matches); err != nil {
			return fmt.Errorf("condition matches must be a valid RE2 expression: %w", err)
		}
		if c.Empty {
			return fmt.Errorf("condition matches cannot require empty observations")
		}
	}
	if hasROI {
		if _, ok := rois[c.ROI]; rois != nil && !ok && c.ROI != StuckReading {
			return fmt.Errorf("condition refers to unknown ROI %q", c.ROI)
		}
		if !hasPred {
			return fmt.Errorf("condition on ROI %q needs a predicate", c.ROI)
		}
		if c.NotEmpty && c.Empty {
			return fmt.Errorf("condition on ROI %q cannot require both empty and not_empty", c.ROI)
		}
		if c.Min != nil && !finite(*c.Min) || c.Max != nil && !finite(*c.Max) {
			return fmt.Errorf("condition on ROI %q has nonfinite numeric bound", c.ROI)
		}
		if c.Min != nil && c.Max != nil && *c.Min > *c.Max {
			return fmt.Errorf("condition on ROI %q has min > max", c.ROI)
		}
	}
	if c.Compare != nil {
		if err := c.Compare.validate(rois); err != nil {
			return err
		}
	}
	if !hasROI && c.Compare == nil && strings.TrimSpace(c.LastAction) == "" && len(c.All) == 0 && len(c.Any) == 0 {
		return fmt.Errorf("empty condition")
	}
	for i := range c.All {
		if err := c.All[i].validateDepth(rois, depth+1); err != nil {
			return err
		}
	}
	for i := range c.Any {
		if err := c.Any[i].validateDepth(rois, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// Match reports whether readings and lastAction satisfy the condition.
func (c Condition) Match(readings map[string]string, lastAction string) bool {
	if c.Matches != "" {
		// Preserve the complete original reading, including case and spacing.
		// An absent/blank observation never proves a regex condition, even
		// when the expression itself could match an empty string.
		text := readings[c.ROI]
		if c.ROI == "" || strings.TrimSpace(text) == "" || utf8.RuneCountInString(c.Matches) > 256 {
			return false
		}
		matched, err := regexp.MatchString(c.Matches, text)
		if err != nil || !matched {
			return false
		}
	}
	if c.LastAction != "" {
		want := strings.TrimSpace(c.LastAction)
		if strings.EqualFold(want, "none") {
			if strings.TrimSpace(lastAction) != "" {
				return false
			}
		} else if !strings.EqualFold(strings.TrimSpace(lastAction), want) {
			return false
		}
	}
	if c.ROI != "" {
		raw := strings.TrimSpace(readings[c.ROI])
		lower := strings.ToLower(raw)
		if c.Empty && raw != "" {
			return false
		}
		if c.NotEmpty && raw == "" {
			return false
		}
		if c.Equals != "" && !strings.EqualFold(raw, strings.TrimSpace(c.Equals)) {
			return false
		}
		if c.Contains != "" && !strings.Contains(lower, strings.ToLower(c.Contains)) {
			return false
		}
		if c.NotContains != "" && strings.Contains(lower, strings.ToLower(c.NotContains)) {
			return false
		}
		if c.Min != nil || c.Max != nil {
			num, ok := parseFirstNumber(raw)
			if !ok {
				return false
			}
			if c.Min != nil && num < *c.Min {
				return false
			}
			if c.Max != nil && num > *c.Max {
				return false
			}
		}
	}
	if c.Compare != nil && !c.Compare.match(readings) {
		return false
	}
	for i := range c.All {
		if !c.All[i].Match(readings, lastAction) {
			return false
		}
	}
	if len(c.Any) > 0 {
		matched := false
		for i := range c.Any {
			if c.Any[i].Match(readings, lastAction) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// ROIs returns all ROI names referenced by the condition tree.
func (c Condition) ROIs() []string {
	seen := map[string]bool{}
	var out []string
	var walk func(Condition)
	walk = func(cur Condition) {
		names := []string{cur.ROI}
		if cur.Compare != nil {
			names = append(names, cur.Compare.LeftROI, cur.Compare.RightROI)
		}
		for _, name := range names {
			if name != "" && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
		for _, sub := range cur.All {
			walk(sub)
		}
		for _, sub := range cur.Any {
			walk(sub)
		}
	}
	walk(c)
	return out
}

func parseFirstNumber(s string) (float64, bool) {
	s = strings.ReplaceAll(s, "−", "-")
	m := firstNumberPattern.FindString(s)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(m, 64)
	if err != nil || !finite(v) {
		return 0, false
	}
	return v, true
}
