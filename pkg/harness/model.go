package harness

import (
	"context"
	"net/http"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Model answers one tool-use request.
type Model interface {
	Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error)
	// Name is the model id the request names, for pricing and the log.
	Name() string
}

// Endpoint is an OpenAI-compatible model: Responses function tools when
// API is "responses", Chat Completions tools otherwise.
type Endpoint struct {
	BaseURL, APIKey, Model string
	API, ReasoningEffort   string
	Client                 *http.Client
}

func (e Endpoint) Name() string { return e.Model }

func (e Endpoint) Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
	req.Model, req.Effort = e.Model, e.ReasoningEffort
	if e.API == "responses" {
		return transport.ResponsesTurn(ctx, e.Client, e.BaseURL, e.APIKey, req)
	}
	req.Effort = ""
	return transport.ChatTurn(ctx, e.Client, e.BaseURL, e.APIKey, req)
}
