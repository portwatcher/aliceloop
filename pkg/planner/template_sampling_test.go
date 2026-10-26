package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileExplicitHalfPixelTemplateSampling(t *testing.T) {
	const body = `version: "1.0"
name: observed_map_icon
target: {driver: sim}
perception:
  rois:
    icon: {type: template, template: icon.png, rect: [0, 0, 1, 1], threshold: 0.93, sampling: half_pixel}
choices:
  - id: select_icon
    when: {roi: icon, not_empty: true}
    steps: [{action: tap_match, roi: icon}]
tasks: [select_icon]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	server := httptest.NewServer(fake)
	defer server.Close()
	p := Planner{BaseURL: server.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Use the supplied icon and validated half-pixel sampling; keep threshold 0.93 and select only a unique current target.", CompileOptions{})
	if err != nil || r == nil {
		t.Fatalf("compile: %+v %v", r, err)
	}
	roi := r.Perception.ROIs["icon"]
	if roi.Sampling != "half_pixel" || roi.Threshold != .93 || roi.Rotations != 0 || roi.MaxMatches != 0 {
		t.Fatalf("changed supplied strategy: %+v", roi)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests: %d", len(fake.requests))
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, contract := range []string{"sampling: half_pixel", "Ordinary single-best readings do not prove uniqueness", "later target miss stops before occlusion tracking", "player ROI must omit sampling"} {
		if !strings.Contains(guide, contract) {
			t.Fatalf("compiler lacks %q", contract)
		}
	}
}
