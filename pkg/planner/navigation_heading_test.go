package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestCompileDisplacementHeading(t *testing.T) {
	const body = `version: "1.0"
name: map_with_ambiguous_angle
target: {driver: sim}
perception:
  rois:
    map_text: {type: screen_text, rect: [0, 0, 1, 1]}
    player: {type: template, template: player.png, rotations: 12, rect: [0, 0, 1, 1]}
    destination: {type: template, template: destination.png, rect: [0, 0, 1, 1]}
navigation:
  localizer: map_marker
  map:
    open: [{action: key_tap, key: M}]
    opened: {roi: map_text, contains: Map}
    close: [{action: key_tap, key: ESC}]
    player: player
    heading: displacement
stages:
  - id: approach
    navigate: {target: map_poi, poi: destination}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, err := p.CompileWithOptions(context.Background(), "Use the provided player marker only for location because its angle is ambiguous; navigate by observed movement.", CompileOptions{})
	if err != nil || r == nil || r.Navigation.Map == nil || r.Navigation.Map.Heading != recipe.MapHeadingDisplacement {
		t.Fatalf("heading policy did not compile: recipe=%+v err=%v", r, err)
	}
	if len(fake.requests) != 1 || !strings.Contains(fake.requests[0][0]["content"].(string), "rotations still locate the marker but their angles are ignored") {
		t.Fatal("compiler did not receive displacement heading semantics")
	}
	if r.Perception.ROIs["player"].Rotations != 12 || r.Navigation.Map.Cone != nil || r.Navigation.HeadingROI != "" {
		t.Fatal("compiled recipe changed the position asset or mixed heading sources")
	}
}
