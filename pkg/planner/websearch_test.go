package planner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// searchedRecipe is what a compile that looked up Diona's hold returns: the
// searched value drives the step and an assumption records its source.
const searchedRecipe = `assumptions:
  - assumption: Diona's held E fires five paws after about 1.5 s.
    basis: web_search
    source: wiki.example.test
    reason: The shield step holds E for this duration.
    verify: Hold E on the device and confirm the shield appears when the hold ends.
result:
  version: "1.0"
  name: diona_shield
  description: Hold Diona's skill for the shield.
  target: {driver: win32, platform: windows, window_title: "Genshin Impact"}
  perception:
    tick_interval_ms: 250
    rois: {}
  knowledge:
    game_rules: Diona shields the team.
  tasks: [shield]
  choices:
    - id: shield
      description: Hold E for the shield.
      steps:
        - {action: key_hold, key: E, duration_ms: 1500, timing: exact}
`

// searchCall is a hosted web_search_call output item as Responses returns it.
var searchCall = map[string]any{"type": "web_search_call", "id": "ws_1", "status": "completed", "action": map[string]string{"type": "search", "query": "Diona elemental skill hold duration"}}

func messageItem(content map[string]any) map[string]any {
	return map[string]any{"type": "message", "content": []any{content}}
}

func textItem(text string) map[string]any {
	return messageItem(map[string]any{"type": "output_text", "text": text, "annotations": []any{map[string]any{"type": "url_citation", "url": "https://wiki.example.test/diona"}}})
}

// fakeResponses replies with the given output items in order and records
// every request body, Responses or Chat Completions.
type fakeResponses struct {
	t       *testing.T
	replies [][]any
	bodies  []map[string]any
}

func (f *fakeResponses) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if e := json.Unmarshal(raw, &body); e != nil {
		f.t.Error(e)
	}
	f.bodies = append(f.bodies, body)
	output := f.replies[0]
	if len(f.replies) > 1 {
		f.replies = f.replies[1:]
	}
	// Message text is a readable fixture; serve the strict reply instead.
	last := output[len(output)-1].(map[string]any)
	if part, _ := last["content"].([]any); last["type"] == "message" && part[0].(map[string]any)["type"] == "output_text" {
		part := part[0].(map[string]any)
		output = append(append([]any(nil), output[:len(output)-1]...), messageItem(map[string]any{"type": part["type"], "text": strictReply(f.t, raw, part["text"].(string)), "annotations": part["annotations"]}))
	}
	if r.URL.Path == "/chat/completions" {
		text := output[len(output)-1].(map[string]any)["content"].([]any)[0].(map[string]any)["text"]
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": text}}}})
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"status": "completed", "usage": map[string]int{"input_tokens": 1000, "output_tokens": 200}, "output": output})
}

func (f *fakeResponses) system(i int) string {
	if messages, ok := f.bodies[i]["messages"].([]any); ok {
		return messages[0].(map[string]any)["content"].(string)
	}
	return f.bodies[i]["input"].([]any)[0].(map[string]any)["content"].(string)
}

// searchTool reports whether request i offered the bounded web_search tool;
// a max_tool_calls without the tool also counts as offered.
func (f *fakeResponses) searchTool(i int) bool {
	tools, ok := f.bodies[i]["tools"].([]any)
	if !ok {
		_, limited := f.bodies[i]["max_tool_calls"]
		return limited
	}
	return len(tools) == 1 && tools[0].(map[string]any)["type"] == "web_search" && f.bodies[i]["max_tool_calls"] == float64(MaxWebSearchCalls)
}

func TestCompileWithWebSearchSendsToolAndReadsResult(t *testing.T) {
	ask := `{"ask_user":{"reason":"The team is account-specific.","questions":[{"id":"team","question":"Who is in your team, in slot order?"}]}}`
	fake := &fakeResponses{t: t, replies: [][]any{
		{searchCall, textItem(ask)},
		{map[string]any{"type": "reasoning"}, searchCall, searchCall, textItem(searchedRecipe)},
	}}
	s := httptest.NewServer(fake)
	defer s.Close()
	var usage transport.UsageTotal
	p := Planner{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low", WebSearch: true, OnUsage: usage.Add}
	clarifier := clarify.Scripted{Answers: map[string]clarify.Answer{"team": {Text: "Diona, Bennett"}}}
	c, err := p.CompileTask(context.Background(), "Shield with Diona", CompileOptions{Clarifier: clarifier})
	if err != nil {
		t.Fatal(err)
	}
	r := c.Recipe
	if r.Name != "diona_shield" || r.Choices[0].Steps[0].DurationMS != 1500 || len(c.Assumptions) != 1 || c.Assumptions[0].Basis != BasisWebSearch || c.Assumptions[0].Source != "wiki.example.test" {
		t.Fatalf("searched result not read: %+v %+v", r, c.Assumptions)
	}
	if len(fake.bodies) != 2 || !fake.searchTool(0) || !fake.searchTool(1) {
		t.Fatalf("web_search tool missing from compile requests: %+v", fake.bodies)
	}
	system := fake.system(0)
	for _, rule := range []string{"Ask only for account-specific facts", "Search the web for such facts instead", "web_search tool is available", "basis web_search", "no citations or links outside assumptions"} {
		if !strings.Contains(system, rule) {
			t.Fatalf("system prompt lacks %q", rule)
		}
	}
	if usage.Requests != 2 || usage.WebSearchCalls != 3 {
		t.Fatalf("usage=%+v", usage)
	}
}

func TestWebSearchStaysOffUnlessEnabledOnResponsesCompile(t *testing.T) {
	fake := &fakeResponses{t: t, replies: [][]any{{textItem(searchedRecipe)}}}
	s := httptest.NewServer(fake)
	defer s.Close()
	p := Planner{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low"}
	if _, err := p.CompileWithOptions(context.Background(), "Shield with Diona", CompileOptions{Clarifier: clarify.Scripted{}}); err != nil {
		t.Fatal(err)
	}
	if fake.searchTool(0) || strings.Contains(fake.system(0), "web_search") || !strings.Contains(fake.system(0), "record it in assumptions as one to look up") {
		t.Fatal("web search offered while disabled")
	}
	p.WebSearch = true
	fake.replies = [][]any{{searchCall, textItem(`{"reason":"close popup","steps":[{"action":"key_tap","key":"ESC"}]}`)}}
	if _, err := p.Recover(context.Background(), `{}`, []byte("png"), "popup"); err != nil || fake.searchTool(1) {
		t.Fatalf("recovery searched or failed: %v", err)
	}
	p.API = ""
	fake.replies = [][]any{{textItem(searchedRecipe)}}
	if _, err := p.Compile(context.Background(), "Shield with Diona"); err != nil {
		t.Fatal(err)
	}
	if fake.searchTool(2) || strings.Contains(fake.system(2), "web_search") {
		t.Fatal("Chat Completions compile offered web search")
	}
}

func TestWebSearchCompileStillRejectsRefusalAndInvalidOutput(t *testing.T) {
	for name, output := range map[string][]any{
		"refusal": {searchCall, messageItem(map[string]any{"type": "refusal", "refusal": "no"})},
		"invalid": {searchCall, textItem("name: [unterminated")},
		// An inline citation after the JSON makes it invalid JSON.
		"cited": {searchCall, textItem(`{"assumptions":[],"result":null} ([wiki](https://wiki.example.test))`)},
		"none":  {searchCall},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeResponses{t: t, replies: [][]any{output}}
			s := httptest.NewServer(fake)
			defer s.Close()
			p := Planner{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low", WebSearch: true}
			if _, err := p.Compile(context.Background(), "Shield with Diona"); err == nil {
				t.Fatal("accepted unusable output")
			}
		})
	}
}
