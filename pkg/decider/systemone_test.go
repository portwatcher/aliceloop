package decider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

func TestSystemOneSendsOneChoiceQuestionInJevFormat(t *testing.T) {
	var got map[string]any
	var header string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Get("TypeSafe-Danger-Zone-Images")
		if r.Header.Get("Authorization") != "Bearer jev-key" {
			t.Errorf("auth %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		w.Write([]byte(`{"model":"jev-1.14.0","answers":{"action":{"type":"choice","choice":"turn_right","probabilities":{"move_forward_probe":0.2,"turn_right":0.8},"confidence":0.7}},"usage":{"input_tokens":30,"output_tokens":0}}`))
	}))
	defer server.Close()
	d := SystemOneDecider{Endpoint: server.URL, APIKey: "jev-key", Dialect: DialectJev, IncludeFrame: true}
	scores, err := d.RankVisualChoices(context.Background(), `{"kind":"unknown_screen"}`, "game rules", candidates, []byte("\x89PNG"))
	if err != nil || scores[0].ChoiceID != "turn_right" || scores[0].Probability != 0.8 || !strings.Contains(scores[0].Reason, "confidence 0.70") {
		t.Fatalf("scores %v err %v", scores, err)
	}
	if got["model"] != "jev-latest" || header != "true" || got["assets"] == nil {
		t.Fatalf("request %v header %q", got, header)
	}
	q := got["questions"].(map[string]any)["action"].(map[string]any)
	criteria := q["criteria"].(map[string]any)
	if q["type"] != "choice" || criteria["turn_right"] != "right" || !strings.Contains(q["instructions"].(string), "game rules") {
		t.Fatalf("question %v", q)
	}
	if state := got["state"].(map[string]any); state["kind"] != "unknown_screen" || state["screen"] == nil {
		t.Fatalf("state %v", state)
	}
	if d.Name() != "jev" {
		t.Fatal(d.Name())
	}
}

func TestSystemOneClefDialectUsesTheImagesArrayAndTheResultEnvelope(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("TypeSafe-Danger-Zone-Images") != "" {
			t.Error("clef takes no TypeSafe header")
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"success":true,"errors":[],"messages":[],"result":{"model":"clef","answers":{"action":{"type":"choice","choice":"move_forward_probe","probabilities":[{"value":"move_forward_probe","probability":0.9},{"value":"turn_right","probability":0.1}],"confidence":0.85}},"usage":{"input_tokens":12}}}`))
	}))
	defer server.Close()
	d := SystemOneDecider{Endpoint: server.URL, Model: "clef-flash", Dialect: DialectClef, IncludeFrame: true}
	scores, err := d.RankVisualChoices(context.Background(), `{"kind":"unknown_screen"}`, "", candidates, []byte("\x89PNG"))
	if err != nil || scores[0].ChoiceID != "move_forward_probe" || scores[0].Probability != 0.9 || d.Name() != "clef" {
		t.Fatalf("scores %v err %v", scores, err)
	}
	images, _ := got["images"].([]any)
	if got["model"] != "clef-flash" || len(images) != 1 || !strings.HasPrefix(images[0].(string), "data:image/png;base64,") || got["assets"] != nil {
		t.Fatalf("request %v", got)
	}
	// Without a frame nothing image-related is sent.
	got = nil
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err != nil || got["images"] != nil {
		t.Fatalf("text only: %v %v", err, got)
	}
}

func TestSystemOneRejectsRefusalsUnlistedIdsAndBadStates(t *testing.T) {
	reply := `{"answers":{"action":{"type":"refusal"}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(reply)) }))
	defer server.Close()
	d := SystemOneDecider{Endpoint: server.URL, Dialect: DialectJev}
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err == nil || !strings.Contains(err.Error(), "no choice answer") {
		t.Fatalf("refusal: %v", err)
	}
	reply = `{"answers":{"action":{"type":"choice","choice":"fly","probabilities":{"fly":1}}}}`
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err == nil || !strings.Contains(err.Error(), "unlisted") {
		t.Fatalf("unlisted: %v", err)
	}
	reply = `{"success":false,"errors":[{"code":5006,"message":"unknown model"}]}`
	if _, err := d.RankChoices(context.Background(), `{}`, "", candidates); err == nil || !strings.Contains(err.Error(), "5006") {
		t.Fatalf("envelope error: %v", err)
	}
	if _, err := d.RankChoices(context.Background(), `[1]`, "", candidates); err == nil {
		t.Fatal("a non-object state must be refused")
	}
	if _, err := (SystemOneDecider{}).RankChoices(context.Background(), `{}`, "", candidates); err == nil {
		t.Fatal("an endpoint is required")
	}
	one := []nav.Choice{{ID: "only", Description: "x"}}
	if scores, err := d.RankChoices(context.Background(), `{}`, "", one); err != nil || scores[0].Probability != 1 {
		t.Fatalf("single candidate: %v %v", scores, err)
	}
}

func TestProvidersBuildFromOptionsWithDefaults(t *testing.T) {
	if names := Names(); strings.Join(names, ",") != "clef,jev,llm,openai_decisions" {
		t.Fatal(names)
	}
	base := Options{BaseURL: "https://api.openai.com/v1", APIKey: "k", Model: "gpt-6-astra", API: "responses", Endpoint: "https://jev.example/v1/systemone"}
	for name, want := range map[string]string{ProviderLLM: "llm", ProviderDecisions: "openai_decisions", ProviderJev: "jev", ProviderClef: "clef"} {
		d, err := Build(name, base)
		if err != nil || d.Name() != want {
			t.Fatalf("%s: %v %v", name, d, err)
		}
	}
	if d, _ := Build(ProviderJev, base); d.(SystemOneDecider).Model != "jev-latest" {
		t.Fatalf("jev default model: %+v", d)
	}
	if d, _ := Build(ProviderDecisions, base); d.(OpenAIDecisionsDecider).Model != "gpt-6-luna" {
		t.Fatalf("decisions default model: %+v", d)
	}
	if _, err := Build("mystery", base); err == nil {
		t.Fatal("unknown provider")
	}
	if _, err := Build(ProviderClef, Options{}); err == nil || !strings.Contains(err.Error(), "jev_endpoint") {
		t.Fatalf("clef without endpoint: %v", err)
	}
	p, _ := Lookup(ProviderJev)
	if !p.Images || p.Priced || !p.Probabilities || !p.Endpoint {
		t.Fatalf("jev capabilities %+v", p)
	}
}

func TestSystemOneOpenRouterDialectPutsAJPEGFrameInTheStateArray(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("TypeSafe-Danger-Zone-Images") != "" || r.Header.Get("Authorization") != "Bearer or-key" {
			t.Errorf("headers %v", r.Header)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"model":"typesafe/jev-1.14","answers":{"action":{"type":"choice","choice":"turn_right","probabilities":{"move_forward_probe":0.1,"turn_right":0.9},"confidence":0.9}},"usage":{"input_tokens":40,"output_tokens":0,"cost":0.0000017},"id":"gen-dec-x","provider":"TypeSafe"}`))
	}))
	defer server.Close()
	// A noisy 1600x900 frame: its PNG is well over OpenRouter's image limit.
	img := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7919 % 251)
	}
	var frame bytes.Buffer
	png.Encode(&frame, img)
	d := SystemOneDecider{Endpoint: server.URL, APIKey: "or-key", Model: "typesafe/jev-1.14", Dialect: DialectOpenRouter, IncludeFrame: true}
	scores, err := d.RankVisualChoices(context.Background(), `{"kind":"decide","node":"Nav"}`, "rules", candidates, frame.Bytes())
	if err != nil || scores[0].ChoiceID != "turn_right" {
		t.Fatalf("scores %v err %v", scores, err)
	}
	if got["model"] != "typesafe/jev-1.14" || got["images"] != nil || got["assets"] != nil {
		t.Fatalf("request %v", got)
	}
	parts := got["state"].([]any)
	if len(parts) != 2 || !strings.Contains(parts[0].(string), `"node":"Nav"`) {
		t.Fatalf("state %v", parts)
	}
	url := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/jpeg;base64,"))
	if err != nil || !strings.HasPrefix(url, "data:image/jpeg;base64,") || len(raw) > MaxOpenRouterImage || len(raw) < 1000 {
		t.Fatalf("image part: %d bytes, %v", len(raw), err)
	}
}

func TestDialectFollowsTheEndpointsHost(t *testing.T) {
	for endpoint, want := range map[string]string{
		"https://openrouter.ai/api/alpha/decisions": DialectOpenRouter,
		"https://api.typesafe.ai/v1/systemone":      DialectJev,
		"https://jev.example/v1/systemone":          DialectJev,
	} {
		if got := DialectFor(endpoint); got != want {
			t.Errorf("%s: %s", endpoint, got)
		}
	}
	d, err := Build(ProviderJev, Options{Endpoint: "https://openrouter.ai/api/alpha/decisions", DecisionModel: "typesafe/jev-1.14"})
	if err != nil || d.(SystemOneDecider).Dialect != DialectOpenRouter || d.Name() != ProviderJev {
		t.Fatalf("%+v %v", d, err)
	}
}
