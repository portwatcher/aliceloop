package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileUIRightmostAlignedPeers(t *testing.T) {
	const body = `version: "1.0"
name: peer_endpoint
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
stages:
  - id: select_endpoint
    ui:
      goal: Select the right endpoint of the complete eligible peer group
      require: {roi: screen, contains: Eligible}
      selector: {shape: circle, below: Rewards, above: Balance, order: rightmost, group: aligned_peers, expected_count: 5}
    until: {roi: screen, contains: Result}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	r, err := (Planner{BaseURL: s.URL, Model: "local"}).Compile(context.Background(), "Use the observed complete group of five similar circles. Select its right endpoint only while Eligible is observed; stop on missing or ambiguous evidence.")
	if err != nil || r == nil {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
	selector := r.Stages[0].UI.Selector
	if selector == nil || selector.Order != "rightmost" || selector.Group != "aligned_peers" || selector.ExpectedCount != 5 || selector.IndexROI != "" {
		t.Fatalf("lost explicit peer group: %+v", selector)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, phrase := range []string{"group: aligned_peers", "spacing may be irregular", "Bare rightmost is invalid", "ui_tap:rightmost circle"} {
		if !strings.Contains(guide, phrase) {
			t.Fatalf("missing compiler contract %q", phrase)
		}
	}
}
