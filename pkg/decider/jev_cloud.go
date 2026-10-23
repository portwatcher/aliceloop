package decider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

type JevCloudDecider struct {
	Endpoint, APIKey string
	Client           *http.Client
}

func (JevCloudDecider) Name() string { return "jev" }
func (d JevCloudDecider) RankChoices(ctx context.Context, state, rules string, choices []recipe.Choice) ([]ScoredChoice, error) {
	if d.Endpoint == "" {
		return nil, fmt.Errorf("ALICELOOP_JEV_ENDPOINT is required")
	}
	var raw json.RawMessage
	if e := json.Unmarshal([]byte(state), &raw); e != nil {
		return nil, e
	}
	candidates := make([]map[string]string, 0, len(choices))
	for _, c := range choices {
		candidates = append(candidates, map[string]string{"id": c.ID, "description": c.Description})
	}
	in := map[string]any{"state": raw, "context": rules, "choices": candidates}
	var response json.RawMessage
	if e := transport.Post(ctx, d.Client, d.Endpoint, d.APIKey, in, &response); e != nil {
		return nil, e
	}
	var scores []ScoredChoice
	if e := json.Unmarshal(response, &scores); e != nil {
		var envelope struct {
			Choices       []ScoredChoice `json:"choices"`
			Probabilities []ScoredChoice `json:"probabilities"`
		}
		if e = json.Unmarshal(response, &envelope); e != nil {
			return nil, e
		}
		scores = envelope.Choices
		if len(scores) == 0 {
			scores = envelope.Probabilities
		}
	}
	return Normalize(scores, choices)
}
