package decider

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

var candidates = []recipe.Choice{{ID: "move_forward_probe", Description: "forward"}, {ID: "turn_right", Description: "right"}}

func TestJevWireContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State   map[string]any `json:"state"`
			Context string         `json:"context"`
			Choices []struct {
				ID string `json:"id"`
			} `json:"choices"`
		}
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			t.Error(e)
		}
		if body.State["tick"] != float64(42) || body.Context != "turn rule" || len(body.Choices) != 2 || body.Choices[0].ID != "move_forward_probe" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("invalid Jev payload: %+v", body)
		}
		w.Write([]byte(`{"probabilities":[{"choice_id":"move_forward_probe","probability":2},{"choice_id":"turn_right","probability":8}]}`))
	}))
	defer server.Close()
	d := JevCloudDecider{Endpoint: server.URL, APIKey: "test-key"}
	scores, e := d.RankChoices(context.Background(), `{"tick":42}`, "turn rule", candidates)
	if e != nil || scores[0].ChoiceID != "turn_right" || math.Abs(scores[0].Probability-.8) > 1e-9 {
		t.Fatalf("ranking=%v err=%v", scores, e)
	}

}
func TestLogprobProvider(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		want           float64
		bad            bool
	}{{"logits", `{"choices":[{"message":{"content":"B"},"logprobs":{"content":[{"top_logprobs":[{"token":"A","logprob":-2.302585092994046},{"token":" B","logprob":-0.1053605156578263},{"token":"Z","logprob":-0.01}]}]}}]}`, .9, false}, {"letter fallback", `{"choices":[{"message":{"content":"B"}}]}`, .95, false}, {"invalid letter", `{"choices":[{"message":{"content":"turn_right"}}]}`, 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/chat/completions" {
					t.Error(r.URL.Path)
				}
				var m map[string]any
				json.NewDecoder(r.Body).Decode(&m)
				if m["max_tokens"] != float64(1) || m["logprobs"] != true || m["top_logprobs"] != float64(10) {
					t.Error("missing logprob request fields")
				}
				w.Write([]byte(tc.response))
			}))
			defer s.Close()
			d := OpenAILogprobsDecider{BaseURL: s.URL + "/v1", Model: "local"}
			scores, e := d.RankChoices(context.Background(), `{}`, "rules", candidates)
			if (e != nil) != tc.bad {
				t.Fatalf("err=%v", e)
			}
			if !tc.bad && (scores[0].ChoiceID != "turn_right" || math.Abs(scores[0].Probability-tc.want) > 1e-8) {
				t.Fatalf("scores=%v", scores)
			}
		})
	}
}
func TestInvalidDistributions(t *testing.T) {
	for _, scores := range [][]ScoredChoice{{{ChoiceID: "unknown", Probability: 1}}, {{ChoiceID: "turn_right", Probability: -1}}, {{ChoiceID: "turn_right", Probability: math.NaN()}}, {{ChoiceID: "turn_right", Probability: 1}, {ChoiceID: "turn_right", Probability: 1}}} {
		if _, e := Normalize(scores, candidates); e == nil {
			t.Fatalf("invalid distribution accepted: %v", scores)
		}
	}
	p := Softmax([]float64{-1001, -1000})
	if math.Abs(p[1]-.7310585786) > 1e-9 || math.Abs(p[0]+p[1]-1) > 1e-9 {
		t.Fatalf("unstable softmax: %v", p)
	}
}
