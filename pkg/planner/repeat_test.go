package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileBoundedObservedStageRepeat(t *testing.T) {
	const body = `version: "1.0"
name: consume_observed_resource
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
    remaining: {type: ocr_number, rect: [0.5, 0, 0.5, 0.2], stages: [check]}
stages:
  - id: work
    until: {roi: screen, contains: Collected}
  - id: check
    until: {roi: screen, contains: Resource}
    repeat: {from: work, while: {roi: remaining, min: 1}, max_iterations: 5}
choices:
  - id: interact
    stage: work
    when: {roi: screen, contains: Ready}
    steps: [{action: key_tap, key: F}]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Repeat the observed work group while the current numeric resource is positive, at most five total iterations.", CompileOptions{})
	if err != nil || r == nil || r.Stages[1].Repeat == nil || r.Stages[1].Repeat.MaxIterations != 5 {
		t.Fatalf("compiled=%+v error=%v", r, err)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, phrase := range []string{"max_iterations", "including the first pass", "missing or invalid", "non-overlapping"} {
		if !strings.Contains(guide, phrase) {
			t.Fatalf("compiler repeat guidance missing %q", phrase)
		}
	}
}
