package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompilerReceivesSameFrameTextRelationContract(t *testing.T) {
	const output = `version: "1.0"
name: observed_text_relation
target: {driver: sim}
perception: {rois: {screen: {rect: [0,0,1,1], type: screen_text}}}
choices:
  - id: confirm
    reflex: true
    stop_after: true
    stop_timeout_ms: 1000
    when: {roi: screen, contains: Materials}
    steps:
      - action: tap_text
        text: Make
        roi: screen
        text_relation: {below: Materials}
        require: {roi: screen, contains: Materials}
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		for _, want := range []string{"text_relation: {below: Materials}", "positive vertical gap", "same new capture on every tap/repeat", `"required":["below"]`} {
			if !strings.Contains(string(body), want) {
				t.Errorf("compiler missing %q", want)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(t, body, output)}}}})
	}))
	defer srv.Close()
	r, err := (Planner{BaseURL: srv.URL, Model: "local"}).Compile(context.Background(), "Select the observed Make button below Materials on the current page.")
	if err != nil || r.Choices[0].Steps[0].TextRelation == nil || r.Choices[0].Steps[0].TextRelation.Below != "Materials" {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
}
