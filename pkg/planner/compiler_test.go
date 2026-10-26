package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestCompilerValidatesModelOutputAndRecovery(t *testing.T) {
	example, e := os.ReadFile("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	response := string(example)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if e := json.Unmarshal(raw, &body); e != nil {
			t.Error(e)
		}
		if body["model"] != "local" {
			t.Error("missing model")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(t, raw, response)}}}})
	}))
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, e := p.Compile(context.Background(), "Run my daily task")
	if e != nil || r.Name != "gacha_daily" {
		t.Fatalf("compile=%v %v", r, e)
	}
	response = "version: 99"
	if _, e = p.Compile(context.Background(), "task"); e == nil {
		t.Fatal("invalid planner recipe accepted")
	}
	response = `{"reason":"Close popup","needs_user":false,"steps":[{"action":"tap","x":25,"y":40}]}`
	recovery, e := p.Recover(context.Background(), `{}`, []byte("png"), "popup")
	if e != nil || len(recovery.Steps) != 1 {
		t.Fatalf("recovery=%v %v", recovery, e)
	}
	response = `{"reason":"execute script","needs_user":false,"steps":[{"action":"shell"}]}`
	if _, e = p.Recover(context.Background(), `{}`, nil, "popup"); e == nil {
		t.Fatal("unsafe recovery action accepted")
	}
}

// TestSchemaGuideDeclaresNavigationNotRecordings keeps the planner pointed
// at navigation and UI legs: locomotion is declared, never recorded.
func TestSchemaGuideDeclaresNavigationNotRecordings(t *testing.T) {
	c, err := compileContract(false, false)
	if err != nil {
		t.Fatal(err)
	}
	contract := schemaGuide + string(c.format.Schema)
	for _, want := range []string{"navigate: {target: map_poi", "target: hud_marker", "free_6dof", "screen_text", "ui: {goal:", "navigation.map"} {
		if !strings.Contains(contract, want) {
			t.Errorf("schema guide lacks %q", want)
		}
	}
	for _, gone := range []string{"tape", "TAPE", "reference:", "recorded route"} {
		if strings.Contains(schemaGuide+clarifyGuide(false), gone) {
			t.Errorf("schema guide still mentions %q", gone)
		}
	}
}
