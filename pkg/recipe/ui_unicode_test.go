package recipe

import (
	"strings"
	"testing"
)

func TestUILengthLimitsCountUnicodeCharacters(t *testing.T) {
	r := Recipe{Perception: Perception{ROIs: map[string]ROI{"screen": {Type: "screen_text"}}}}
	for _, tc := range []struct {
		name  string
		goal  string
		label string
		valid bool
	}{
		{"unicode boundary", strings.Repeat("界", 300), strings.Repeat("项", 64), true},
		{"goal over", strings.Repeat("界", 301), "入口", false},
		{"label over", "目标", strings.Repeat("项", 65), false},
		{"ascii over", strings.Repeat("a", 301), "entry", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Stage{UI: &UIGoal{Goal: tc.goal, Path: []string{tc.label}}, Until: &Condition{ROI: "screen", Contains: "done"}}
			err := r.validateUI(s)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}
