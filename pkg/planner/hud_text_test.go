package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileHUDTextNavigation(t *testing.T) {
	const body = `version: "1.0"
name: approach_visible_label
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
    beacon: {type: color, color: '#ff00ff', rect: [0, 0, 1, 1]}
navigation:
  localizer: none
  steering: ground
  hud_marker: {marker: beacon}
stages:
  - id: approach
    navigate: {target: hud_marker, poi: screen, text: Guide}
    until: {roi: screen, contains: Interact}
  - id: beacon
    navigate: {target: hud_marker}
    until: {roi: screen, contains: Dock}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Follow the exact visible label Guide using full-screen text, stopping only at the separate Interact prompt.", CompileOptions{})
	if err != nil || r == nil || r.Navigation.HUDMarker == nil || r.Navigation.HUDMarker.Marker != "beacon" || r.EffectiveHUDMarker(r.Stages[0].Navigate).MarkerText != "Guide" || r.Stages[0].Until.Contains != "Interact" || r.EffectiveHUDMarker(r.Stages[1].Navigate).Marker != "beacon" {
		t.Fatalf("text navigation failed to compile: recipe=%+v err=%v", r, err)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0][0]["content"].(string), "marker_text") || !strings.Contains(fake.requests[0][0]["content"].(string), "Missing, duplicate or invalid text boxes stop") {
		t.Fatal("compiler did not receive exact text navigation and fail-closed semantics")
	}
}
