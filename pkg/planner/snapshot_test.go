package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileObservedNumericSnapshotAndDelta(t *testing.T) {
	const body = `version: "1.0"
name: verify_observed_consumption
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
    owned: {type: ocr_number, rect: [0.1, 0.2, 0.1, 0.1]}
    unit_cost: {type: ocr_number, rect: [0.3, 0.2, 0.1, 0.1], stages: [before]}
    quantity: {type: ocr_number, rect: [0.5, 0.2, 0.1, 0.1], stages: [before]}
stages:
  - id: before
    until: {roi: screen, contains: Ready}
    snapshot: [owned, unit_cost, quantity]
  - id: verify
    until: {roi: screen, contains: Receipt}
    verify_delta:
      - snapshot: before
        roi: owned
        equals: {amount_roi: unit_cost, factor_roi: quantity, sign: -1}
choices:
  - id: consume_once
    stage: verify
    when: {roi: screen, contains: Ready}
    steps: [{action: key_tap, key: F}]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Capture observed stock, unit cost and quantity before consumption; require the observed decrease to equal captured cost times quantity.", CompileOptions{})
	if err != nil || r == nil || len(r.Stages[0].Snapshot) != 3 || len(r.Stages[1].VerifyDelta) != 1 {
		t.Fatalf("compiled=%+v error=%v", r, err)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, phrase := range []string{"verify_delta", "factor_roi", "before consumption", "same fresh frame", "missing history"} {
		if !strings.Contains(guide, phrase) {
			t.Fatalf("compiler numeric guidance missing %q", phrase)
		}
	}
}
