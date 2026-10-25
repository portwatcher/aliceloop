package planner

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompileUIRequire(t *testing.T) {
	const body = `version: "1.0"
name: authorized_menu
target: {driver: sim}
perception:
  rois:
    screen: {type: screen_text, rect: [0, 0, 1, 1]}
    remaining: {type: ocr_number, rect: [0, 0, 0.1, 0.1]}
stages:
  - id: open
    ui:
      goal: Open the eligible item
      path: [Open]
      require:
        all: [{roi: screen, contains: Menu}, {roi: remaining, min: 1}]
    until: {roi: screen, contains: Result}
`
	fake := &fakeChat{t: t, replies: []string{body}}
	s := httptest.NewServer(fake)
	defer s.Close()
	r, err := (Planner{BaseURL: s.URL, Model: "local"}).Compile(context.Background(), "Open only while the current menu is visible and the observed remaining count is positive; recheck before each input.")
	if err != nil || r == nil || r.Stages[0].UI.Require == nil || len(r.Stages[0].UI.Require.ROIs()) != 2 {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
	guide := fake.requests[0][0]["content"].(string)
	for _, phrase := range []string{"ui.require", "prior stage until does not authorize", "final fresh capture", "unguarded fallback"} {
		if !strings.Contains(guide, phrase) {
			t.Fatalf("missing compiler contract %q", phrase)
		}
	}
}
