package decider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestDecisionsProtocolImagesAndDistribution(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/v1/decisions" || r.Header.Get("Authorization") != "Bearer fixture" || body["model"] != "gpt-6-luna" {
			t.Error("incorrect Decisions route/auth/model")
		}
		encoded, _ := json.Marshal(body)
		if !strings.Contains(string(encoded), "input_json") || !strings.Contains(string(encoded), "data:image/png;base64,") || strings.Contains(string(encoded), "logprobs") {
			t.Error("lost observation or used legacy protocol")
		}
		q := body["questions"].([]any)[0].(map[string]any)
		if q["type"] != "choice" || q["name"] != "action" || len(q["choices"].([]any)) != 2 {
			t.Error("invalid choice question")
		}
		w.Write([]byte(`{"answers":[{"type":"choice","name":"action","choice":"b","probabilities":[{"value":"a","probability":0.1},{"value":"b","probability":0.9}]}]}`))
	}))
	defer s.Close()
	d := OpenAIDecisionsDecider{BaseURL: s.URL + "/v1", APIKey: "fixture", IncludeFrame: true}
	scores, err := (Fallback{Primary: d}).RankVisualChoices(context.Background(), `{"roi_readings":{"menu":"recommended B"}}`, "prefer recommended", []recipe.Choice{{ID: "a"}, {ID: "b"}}, []byte("png"))
	if err != nil || scores[0].ChoiceID != "b" || scores[0].Probability != .9 {
		t.Fatalf("ranking: %+v %v", scores, err)
	}
}

func TestDecisionsRejectsMalformedAnswers(t *testing.T) {
	for _, answer := range []string{
		`{"type":"refusal","name":"action"}`,
		`{"type":"choice","name":"other","choice":"a","probabilities":[]}`,
		`{"type":"choice","name":"action","choice":"unknown","probabilities":[]}`,
		`{"type":"choice","name":"action","choice":"a","probabilities":[{"value":"a","probability":1}]}`,
		`{"type":"choice","name":"action","choice":"a","probabilities":[{"value":"a","probability":1},{"value":"a","probability":0}]}`,
		`{"type":"choice","name":"action","choice":"a","probabilities":[{"value":"a","probability":1.1},{"value":"b","probability":0}]}`,
	} {
		t.Run(answer, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"answers":[` + answer + `]}`)) }))
			defer s.Close()
			_, err := (OpenAIDecisionsDecider{BaseURL: s.URL}).RankChoices(context.Background(), `{}`, "", []recipe.Choice{{ID: "a"}, {ID: "b"}})
			if err == nil {
				t.Fatal("accepted malformed answer")
			}
		})
	}
}

func TestDecisionsTimeoutFallsBackInGuardOrderAndCancellationStops(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(100 * time.Millisecond):
		}
	}))
	defer s.Close()
	choices := []recipe.Choice{{ID: "custom_a", When: &recipe.Condition{ROI: "menu", NotEmpty: true}}, {ID: "custom_b", When: &recipe.Condition{ROI: "menu", NotEmpty: true}}}
	warnings := 0
	f := Fallback{Primary: OpenAIDecisionsDecider{BaseURL: s.URL, Client: &http.Client{Timeout: 20 * time.Millisecond}}, OnError: func(error) { warnings++ }}
	scores, err := f.RankChoices(context.Background(), `{}`, "", choices)
	if err != nil || scores[0].ChoiceID != "custom_a" || warnings != 1 {
		t.Fatalf("timeout fallback: %+v %v warnings=%d", scores, err, warnings)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.RankChoices(ctx, `{}`, "", choices); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}
