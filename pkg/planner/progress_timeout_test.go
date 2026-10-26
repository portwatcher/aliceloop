package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileSeparateProgressAndAbsoluteTimeouts(t *testing.T) {
	const body = `version: "1.0"
name: bounded_observation
target: {driver: sim}
escalation: {stage_timeout_ms: 600000, progress_timeout_ms: 120000, no_change_repeats: 3, stop_only: true}
choices:
  - id: inspect
    steps: [{action: wait, duration_ms: 1}]
tasks: [inspect]
`
	fake := &fakeChat{t: t, replies: []string{body}}
	server := httptest.NewServer(fake)
	defer server.Close()
	p := Planner{BaseURL: server.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Keep a 120-second no-progress deadline, 600-second absolute cap and three unchanged observations.", CompileOptions{})
	if err != nil || r == nil {
		t.Fatalf("compile: %+v %v", r, err)
	}
	e := r.Escalation
	if e == nil || e.ProgressTimeoutMS != 120000 || e.StageTimeoutMS != 600000 || e.NoChangeRepeats != 3 || !e.StopOnly {
		t.Fatalf("lost bounds: %+v", e)
	}
	if len(fake.requests) != 1 {
		t.Fatalf("requests=%d", len(fake.requests))
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, contract := range []string{"progress_timeout_ms", "historical best", "first fix only establishes a baseline", "including menus", "Do not restart a run"} {
		if !strings.Contains(guide, contract) {
			t.Fatalf("missing compiler contract %q", contract)
		}
	}
}
