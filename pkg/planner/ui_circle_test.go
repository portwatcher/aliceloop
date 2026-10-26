package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileCircleRowSelector(t *testing.T) {
	const body = `version: "1.0"
name: observed_controls
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
    claimed: {type: ocr_number, rect: [0.1, 0.2, 0.1, 0.1], text_pattern: '^[0-9]+', stages: [claim]}
stages:
  - id: claim
    ui:
      goal: Select the next eligible reward
      selector: {shape: circle, below: Rewards, above: Balance, order: leftmost, expected_count: 4, index_roi: claimed}
    until: {roi: claimed, contains: "4"}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	server := httptest.NewServer(fake)
	defer server.Close()
	p := Planner{BaseURL: server.URL, Model: "local"}
	r, err := p.Compile(context.Background(), "Use the supplied observed geometry and numeric assets for the eligible row.")
	if err != nil || r == nil || len(r.Stages) != 1 || r.Stages[0].UI == nil || r.Stages[0].UI.Selector == nil {
		t.Fatalf("selector did not compile: recipe=%+v err=%v", r, err)
	}
	s := r.Stages[0].UI.Selector
	if s.Shape != "circle" || s.ExpectedCount != 4 || s.IndexROI != "claimed" {
		t.Fatalf("selector lost fields: %+v", s)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, rule := range []string{
		`"expected_count":{"maximum":32,"minimum":2`, "pure nonnegative ASCII integer",
		"Distant same-height controls may be separate",
		"an extra circle that extends the same regular spacing rejects any shorter subset",
		"duplicate/overlapping detections", "a second qualifying row",
		"never takes an arbitrary leftmost subset", "Geometric location does not prove eligibility",
	} {
		if !strings.Contains(guide, rule) {
			t.Fatalf("compiler contract missing %q", rule)
		}
	}
}
