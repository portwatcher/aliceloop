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

func TestCompilerReceivesChooseAndSameFrameRequireContract(t *testing.T) {
	const output = `version: "1.0"
name: cleanup
target: {driver: sim}
perception: {rois: {screen: {rect: [0,0,1,1], type: screen_text}}}
choices:
  - id: exit
    reflex: true
    stop_after: true
    stop_timeout_ms: 1000
    when: {roi: screen, contains: Dialog}
    steps:
      - action: choose
        cases:
          - when: {roi: screen, contains: Confirm}
            steps: [{action: tap_text, text: Confirm, roi: screen, require: {roi: screen, contains: Dialog}}]
          - when: {roi: screen, contains: Failed}
            steps: [{action: tap_text, text: Exit, roi: screen, require: {roi: screen, contains: Failed}}]
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		for _, want := range []string{"action: choose", "require: CONDITION", "same new capture", "128 total static steps"} {
			if !strings.Contains(string(body), want) {
				t.Errorf("compiler missing %q", want)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(t, body, output)}}}})
	}))
	defer srv.Close()
	r, err := (Planner{BaseURL: srv.URL, Model: "local"}).Compile(context.Background(), "Compile the observed alternative cleanup pages without guessing a button.")
	if err != nil || len(r.Choices[0].Steps[0].Cases) != 2 || r.Choices[0].Steps[0].Cases[0].Steps[0].Require == nil {
		t.Fatalf("recipe=%+v err=%v", r, err)
	}
}

func TestRecoveryCannotHideLongStepsInsideChoose(t *testing.T) {
	const response = `{"reason":"nested work","needs_user":false,"steps":[{"action":"choose","cases":[{"when":{"roi":"screen","contains":"A"},"steps":[{"action":"wait","duration_ms":20000}]},{"when":{"roi":"screen","contains":"B"},"steps":[{"action":"wait","duration_ms":1}]}]}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(t, body, response)}}}})
	}))
	defer srv.Close()
	_, err := (Planner{BaseURL: srv.URL, Model: "local"}).Recover(context.Background(), "{}", nil, "fixture")
	if err == nil || !strings.Contains(err.Error(), "simple input steps") {
		t.Fatalf("nested recovery accepted: %v", err)
	}
}
