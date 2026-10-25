package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileMapTargetOcclusion(t *testing.T) {
	const body = `version: "1.0"
name: temporary_map_occlusion
target: {driver: sim}
perception:
  rois:
    text: {type: screen_text, rect: [0, 0, 1, 1]}
    player: {type: template, template: player.png, rotations: 36, rect: [0, 0, 1, 1]}
    target: {type: template, template: target.png, rect: [0, 0, 1, 1]}
navigation:
  localizer: map_marker
  map:
    open: [{action: key_tap, key: M}]
    opened: {roi: text, contains: Map}
    close: [{action: key_tap, key: ESC}]
    player: player
    heading: displacement
    target_occlusion: {max_fixes: 6, max_age_ms: 60000}
stages:
  - id: approach
    navigate: {target: map_poi, poi: target}
    until: {roi: text, contains: Interact}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "The player sometimes covers the POI. Briefly track against the directly observed map; finish only on the interaction prompt.", CompileOptions{})
	if err != nil || r == nil || r.Navigation.Map == nil || r.Navigation.Map.TargetOcclusion == nil {
		t.Fatalf("occlusion policy did not compile: %+v %v", r, err)
	}
	if policy := r.Navigation.Map.TargetOcclusion; policy.MaxFixes != 6 || policy.MaxAgeMS != 60000 || r.Stages[0].Until == nil {
		t.Fatalf("limits or observed completion lost: %+v", r)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0][0]["content"].(string), "inferred frame never replaces the direct anchor") {
		t.Fatal("compiler did not receive tracking evidence limits")
	}
}
