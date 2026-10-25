package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileUIFocus(t *testing.T) {
	const body = `version: "1.0"
name: focus_materials
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
stages:
  - id: open
    ui:
      goal: Open materials
      focus: {key_hint: F, target: Craft, scroll_dy: 1, max_steps: 6}
    until: {roi: screen, contains: Materials}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Read the selected row from its F key hint; scroll one notch and reread until Craft is selected, activate once, and require the Materials panel.", CompileOptions{})
	if err != nil || r == nil || r.Stages[0].UI.Focus == nil || r.Stages[0].UI.Focus.Target != "Craft" || r.Stages[0].UI.Focus.MaxSteps != 6 {
		t.Fatalf("focus failed to compile: recipe=%+v error=%v", r, err)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0][0]["content"].(string), "ui.focus") || !strings.Contains(fake.requests[0][0]["content"].(string), "same-frame key hint") {
		t.Fatal("compiler lacks focus observation contract")
	}
}
