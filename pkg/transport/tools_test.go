package transport

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/spend"
)

func pngDataURL(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func turnRequest(t *testing.T, img string) TurnRequest {
	return TurnRequest{
		Model: "gpt-6-astra", System: "guide", MaxOutputTokens: 100,
		Messages: []TurnMessage{
			{Role: "user", Text: "task", Images: []TurnImage{{Label: "img-0001", DataURL: img}}},
			{Role: "assistant", Text: "looking", Calls: []ToolCall{{ID: "c1", Name: "screenshot", Arguments: "{}"}}},
			{Role: "tool", CallID: "c1", Text: `{"image":"img-0002"}`},
		},
		Tools: []FunctionTool{{Name: "screenshot", Description: "capture", Parameters: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`)}},
	}
}

func TestResponsesTurnSendsFunctionToolsAndReadsCalls(t *testing.T) {
	var got map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("path %s", r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		fmt.Fprint(w, `{"status":"completed","usage":{"input_tokens":900,"output_tokens":20},"output":[
			{"type":"reasoning"},
			{"type":"message","content":[{"type":"output_text","text":"next"}]},
			{"type":"function_call","call_id":"c2","name":"ocr","arguments":"{\"image\":\"img-0002\"}"}]}`)
	}))
	defer s.Close()
	ctx, g := guardedContext(t, 1)
	reply, err := ResponsesTurn(ctx, s.Client(), s.URL+"/v1", "", turnRequest(t, pngDataURL(t, 1280, 720)))
	if err != nil {
		t.Fatal(err)
	}
	if reply.Text != "next" || len(reply.Calls) != 1 || reply.Calls[0] != (ToolCall{ID: "c2", Name: "ocr", Arguments: `{"image":"img-0002"}`}) || reply.Usage.InputTokens != 900 {
		t.Fatalf("reply %+v", reply)
	}
	input := got["input"].([]any)
	if len(input) != 5 || input[3].(map[string]any)["type"] != "function_call" || input[4].(map[string]any)["type"] != "function_call_output" {
		t.Fatalf("input items: %d", len(input))
	}
	tool := got["tools"].([]any)[0].(map[string]any)
	if tool["type"] != "function" || tool["strict"] != true || got["parallel_tool_calls"] != true || got["store"] != false {
		t.Fatalf("request %v", got)
	}
	if snap, _ := g.Snapshot(ctx); snap.Pending != 0 || snap.Requests != 1 {
		t.Fatalf("not settled: %+v", snap)
	}
}

func TestChatTurnSendsToolMessages(t *testing.T) {
	var got map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&got)
		fmt.Fprint(w, `{"usage":{"prompt_tokens":50,"completion_tokens":5},"choices":[{"finish_reason":"tool_calls","message":{"content":"","tool_calls":[{"id":"c9","type":"function","function":{"name":"finish","arguments":"{\"summary\":\"x\"}"}}]}}]}`)
	}))
	defer s.Close()
	ctx, _ := guardedContext(t, 1)
	reply, err := ChatTurn(ctx, s.Client(), s.URL, "", turnRequest(t, pngDataURL(t, 64, 64)))
	if err != nil || len(reply.Calls) != 1 || reply.Calls[0].Name != "finish" || reply.Usage.OutputTokens != 5 {
		t.Fatalf("reply %+v: %v", reply, err)
	}
	messages := got["messages"].([]any)
	if messages[2].(map[string]any)["tool_calls"] == nil || messages[3].(map[string]any)["role"] != "tool" {
		t.Fatalf("messages %v", messages)
	}
	if _, ok := got["tools"].([]any)[0].(map[string]any)["function"]; !ok {
		t.Fatalf("tools %v", got["tools"])
	}
}

func TestImageTokenBound(t *testing.T) {
	if n, ok := imageTokenBound(pngDataURL(t, 1280, 720)); !ok || n != 3865 {
		t.Fatalf("1280x720: %d %v", n, ok)
	}
	for _, bad := range []string{pngDataURL(t, 2049, 10), "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQ", "data:image/png;base64,AA=="} {
		if _, ok := imageTokenBound(bad); ok {
			t.Fatalf("bounded %q", bad[:30])
		}
	}
}

func TestGuardBoundsSmallPNGsAndRefusesOtherwise(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":"completed","output":[]}`)
	}))
	defer s.Close()
	// $0.20 fits a 1280×720 image (3865 tokens at $22/M, plus the text and output bounds: about $0.13) but not
	// the two-million-token envelope an unreadable image reserves.
	ctx, g := guardedContext(t, .2)
	if _, err := ResponsesTurn(ctx, s.Client(), s.URL, "", turnRequest(t, pngDataURL(t, 1280, 720))); err != nil {
		t.Fatal(err)
	}
	if snap, _ := g.Snapshot(ctx); snap.Requests != 1 || snap.Pending != 1 || snap.ChargedUSD > .15 {
		t.Fatalf("reservation %+v", snap)
	}
	if _, err := ResponsesTurn(ctx, s.Client(), s.URL, "", turnRequest(t, pngDataURL(t, 4000, 100))); !errors.Is(err, spend.ErrBudget) {
		t.Fatalf("large image not reserved at the envelope: %v", err)
	}
	for _, request := range []map[string]any{
		{"model": "gpt-6-astra", "max_output_tokens": 10, "tool_choice": map[string]any{"type": "function"}},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "tools": []any{map[string]any{"type": "code_interpreter"}}},
		{"model": "gpt-6-astra", "max_output_tokens": 10, "tools": []any{map[string]any{"type": "function"}, map[string]any{"type": "web_search"}}},
	} {
		var out any
		if err := Post(ctx, s.Client(), s.URL+"/responses", "", request, &out); err == nil {
			t.Fatalf("accepted %v", request)
		}
	}
}
