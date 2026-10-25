package recipe

import (
	"fmt"
	"sort"
	"strings"
)

// Reference ties a stage to the tape frame that showed its checkpoint. On
// escalation the planner receives that frame and these readings as what the
// screen should look like, instead of only the problem text.
type Reference struct {
	Tape     string            `yaml:"tape,omitempty" json:"tape,omitempty"`
	Frame    string            `yaml:"frame,omitempty" json:"frame,omitempty"`
	Readings map[string]string `yaml:"readings,omitempty" json:"readings,omitempty"`
	Note     string            `yaml:"note,omitempty" json:"note,omitempty"`
}

func (r *Reference) Validate() error {
	if r == nil {
		return nil
	}
	if len(r.Tape) > 1024 || len(r.Frame) > 1024 {
		return fmt.Errorf("reference paths exceed 1024 characters")
	}
	if len(r.Note) > 500 {
		return fmt.Errorf("reference note exceeds 500 characters")
	}
	if len(r.Readings) > 64 {
		return fmt.Errorf("reference has more than 64 readings")
	}
	for name, value := range r.Readings {
		if name == "" || len(name) > 64 || len(value) > 256 {
			return fmt.Errorf("reference reading %q is invalid", name)
		}
	}
	if r.Frame == "" && len(r.Readings) == 0 && r.Note == "" {
		return fmt.Errorf("reference needs a frame, readings, or a note")
	}
	return nil
}

// Expected renders the readings and note as one line for the planner.
func (r *Reference) Expected() string {
	if r == nil {
		return ""
	}
	names := make([]string, 0, len(r.Readings))
	for name := range r.Readings {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names)+1)
	for _, name := range names {
		parts = append(parts, name+"="+strings.TrimSpace(r.Readings[name]))
	}
	if r.Note != "" {
		parts = append(parts, r.Note)
	}
	return strings.Join(parts, "; ")
}
