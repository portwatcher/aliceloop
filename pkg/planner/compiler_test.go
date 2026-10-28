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

func TestCompilerValidatesModelOutput(t *testing.T) {
	response := strings.Replace(validTask, "repair_fixture", "gacha_daily", 1)
	var system string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if e := json.Unmarshal(raw, &body); e != nil {
			t.Error(e)
		}
		if body["model"] != "local" {
			t.Error("missing model")
		}
		system = instructions(t, raw)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": strictReply(t, raw, response)}}}})
	}))
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "local"}
	r, e := compileTask(context.Background(), p, "Run my daily task", CompileOptions{})
	if e != nil || r.Name != "gacha_daily" {
		t.Fatalf("compile=%v %v", r, e)
	}
	if !strings.HasPrefix(system, testTarget.Instructions) || !strings.Contains(system, "never stops to wait for a person") {
		t.Fatalf("system prompt: %s", system)
	}
	response = "version: 99"
	if _, e = compileTask(context.Background(), p, "task", CompileOptions{}); e == nil {
		t.Fatal("invalid planner output accepted")
	}
	response = strings.Replace(validTask, "name: repair_fixture", `name: ""`, 1)
	if _, e = compileTask(context.Background(), p, "task", CompileOptions{}); e == nil || !strings.Contains(e.Error(), "invalid result") {
		t.Fatalf("the target's validation did not run: %v", e)
	}
	if _, e = Compile(context.Background(), p, Target[testTask]{}, "task", CompileOptions{}); e == nil {
		t.Fatal("a target without a name compiled")
	}
}
