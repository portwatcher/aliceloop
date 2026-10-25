package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResponsesTextConvertsImagesAndExcludesReasoningIncompatibleParameters(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/responses" || body["model"] != "gpt-6-astra" || body["store"] != false || body["max_output_tokens"] != float64(8192) {
			t.Error("incorrect Responses request")
		}
		for _, name := range []string{"messages", "temperature", "max_tokens", "logprobs", "top_logprobs"} {
			if _, ok := body[name]; ok {
				t.Errorf("incompatible parameter %s", name)
			}
		}
		if _, ok := body["tools"]; ok {
			t.Error("tools sent without web search")
		}
		if _, ok := body["max_tool_calls"]; ok {
			t.Error("max_tool_calls sent without web search")
		}
		if body["reasoning"].(map[string]any)["effort"] != "low" {
			t.Error("lost reasoning effort")
		}
		input := body["input"].([]any)
		parts := input[1].(map[string]any)["content"].([]any)
		if len(input) != 2 || parts[1].(map[string]any)["image_url"] != "data:image/png;base64,cG5n" || parts[1].(map[string]any)["type"] != "input_image" {
			t.Error("lost multimodal input")
		}
		w.Write([]byte(`{"status":"completed","usage":{"input_tokens":100,"output_tokens":20},"output":[{"type":"reasoning"},{"type":"message","content":[{"type":"output_text","text":"first"},{"type":"output_text","text":"second"}]}]}`))
	}))
	defer s.Close()
	usageCalls := 0
	text, err := ResponsesText(context.Background(), s.Client(), s.URL, "fixture", "gpt-6-astra", "low", []any{
		map[string]string{"role": "system", "content": "rules"},
		map[string]any{"role": "user", "content": []any{map[string]string{"type": "text", "text": "prompt"}, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64,cG5n"}}}},
	}, 8192, 0, func(u Usage) {
		usageCalls++
		if u.InputTokens != 100 || u.OutputTokens != 20 {
			t.Error("lost usage")
		}
	})
	if err != nil || text != "firstsecond" || usageCalls != 1 {
		t.Fatalf("text=%q err=%v usage=%d", text, err, usageCalls)
	}
}

func TestResponsesRejectsIncompleteRefusedAndEmptyOutput(t *testing.T) {
	for _, reply := range []string{
		`{"status":"incomplete","output":[{"type":"message","content":[{"type":"output_text","text":"partial"}]}]}`,
		`{"status":"completed","output":[{"type":"message","content":[{"type":"refusal"}]}]}`,
		`{"status":"completed","output":[{"type":"reasoning"}]}`,
		`{"status":"completed","output":[{"type":"web_search_call","status":"completed","action":{"type":"search","query":"hold"}},{"type":"message","content":[{"type":"refusal","refusal":"no"}]}]}`,
		`{"status":"completed","output":[{"type":"web_search_call","status":"completed","action":{"type":"search","query":"hold"}}]}`,
		`{"status":"incomplete","output":[{"type":"web_search_call","status":"in_progress"}]}`,
	} {
		t.Run(reply, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(reply)) }))
			defer s.Close()
			if _, err := ResponsesText(context.Background(), s.Client(), s.URL, "", "gpt-6-astra", "low", nil, 1024, 3, nil); err == nil {
				t.Fatal("accepted unusable generation")
			}
		})
	}
}

func TestResponsesWebSearchToolIsBoundedAndCounted(t *testing.T) {
	var body map[string]any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"status":"completed","usage":{"input_tokens":900,"output_tokens":40},"output":[
			{"type":"reasoning"},
			{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"Diona E hold duration"}},
			{"type":"web_search_call","id":"ws_2","status":"completed","action":{"type":"open_page","url":"https://example.test/diona"}},
			{"type":"message","content":[{"type":"output_text","text":"answer","annotations":[{"type":"url_citation","url":"https://example.test/diona","start_index":0,"end_index":6}]}]}]}`))
	}))
	defer s.Close()
	var total UsageTotal
	text, err := ResponsesText(context.Background(), s.Client(), s.URL, "", "gpt-6-astra", "low", []any{map[string]string{"role": "user", "content": "rules"}}, 1024, 3, total.Add)
	if err != nil || text != "answer" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search" || body["max_tool_calls"] != float64(3) {
		t.Fatalf("web search not requested: tools=%v max_tool_calls=%v", body["tools"], body["max_tool_calls"])
	}
	if total.Requests != 1 || total.WebSearchCalls != 2 || total.InputTokens != 900 {
		t.Fatalf("usage=%+v", total)
	}
	if got := total.String(); got != "requests 1, input tokens 900 (cached 0), output tokens 40, web searches 2" {
		t.Fatalf("summary=%q", got)
	}
	if _, err = ResponsesText(context.Background(), s.Client(), s.URL, "", "gpt-6-astra", "low", nil, 1024, 0, total.Add); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["tools"]; ok {
		t.Fatal("tools sent with web search off")
	}
}
