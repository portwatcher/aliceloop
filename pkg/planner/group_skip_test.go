package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileObservedGroupEntrySkip(t *testing.T) {
	const body = `version: "1.0"
name: observed_group_entry
target: {driver: sim}
perception:
  rois:
    count: {type: ocr_number, rect: [0, 0, 0.1, 0.1]}
stages:
  - id: start
    until: {roi: count, not_empty: true}
  - id: verify
    until: {roi: count, not_empty: true}
    repeat:
      from: start
      while: {roi: count, min: 1}
      skip_when: {roi: count, equals: "0"}
      max_iterations: 5
choices:
  - id: observe
    stage: verify
    steps: [{action: wait, duration_ms: 1}]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Only skip this group when current count is already zero; persist the entry decision before input.", CompileOptions{})
	if err != nil || r.Stages[1].Repeat.SkipWhen == nil {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, phrase := range []string{"skip_when", "first entry", "before any input", "unknown", "missing history"} {
		if !strings.Contains(guide, phrase) {
			t.Fatalf("missing compiler guidance %q", phrase)
		}
	}
}
