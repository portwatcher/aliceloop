package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileOCRTextGroups(t *testing.T) {
	const body = `version: "1.0"
name: inspect_material_pair
target: {driver: sim}
perception:
  rois:
    stock: {type: ocr_number, rect: [0.1, 0.2, 0.2, 0.1], text_pattern: '^([0-9]+)/([0-9]+)$', text_group: 1}
    cost: {type: ocr_number, rect: [0.1, 0.2, 0.2, 0.1], text_pattern: '^([0-9]+)/([0-9]+)$', text_group: 2}
choices:
  - id: observed
    when: {compare: {left_roi: stock, right_roi: cost, op: gte}}
    complete: true
    steps: [{action: wait, duration_ms: 1}]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Use the supplied calibrated numeric field, verify its whole owned/required format and extract both values for a strict current comparison. Do not act or invent a cost.", CompileOptions{})
	if err != nil || r == nil || r.Perception.ROIs["stock"].TextGroup != 1 || r.Perception.ROIs["cost"].TextGroup != 2 {
		t.Fatalf("capture-group recipe failed: %+v error=%v", r, err)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0][0]["content"].(string), "text_group") || !strings.Contains(fake.requests[0][0]["content"].(string), "unique complete pattern match") {
		t.Fatal("compiler lacks extraction semantics")
	}
}
