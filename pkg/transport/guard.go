package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/spend"
)

type spendContextKey struct{}

// WithSpendGuard propagates a shared spending ceiling through compilation,
// runtime decisions, recovery, and OCR. Unconfigured callers remain compatible
// with local OpenAI-compatible services. A configured guard never exempts a URL.
func WithSpendGuard(ctx context.Context, guard *spend.Guard) context.Context {
	return context.WithValue(ctx, spendContextKey{}, guard)
}

// Responses defaults to the project's service tier when this field is absent.
// Bind the request to the priced tier instead of inheriting a priority setting.
// Decisions has a separate pricing contract and no service_tier request field.
func guardServiceTier(ctx context.Context, endpoint string, body []byte) ([]byte, error) {
	if ctx.Value(spendContextKey{}) == nil {
		return body, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.TrimSuffix(u.Path, "/"), "/decisions") {
		return body, nil
	}
	// Raw values keep nested key order, such as the property order of a
	// structured output schema, which models follow when they write.
	var data map[string]json.RawMessage
	if err = json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("spend guard requires an object request")
	}
	if _, exists := data["service_tier"]; !exists {
		data["service_tier"] = json.RawMessage(`"default"`)
	}
	return json.Marshal(data)
}

func reserveRequest(ctx context.Context, endpoint string, body []byte) (*spend.Ticket, error) {
	value := ctx.Value(spendContextKey{})
	if value == nil {
		return nil, nil
	}
	guard, ok := value.(*spend.Guard)
	if !ok || guard == nil {
		return nil, fmt.Errorf("invalid spend guard")
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, err
	}
	if err = pricedOrigin(u); err != nil {
		return nil, err
	}
	path := strings.TrimSuffix(u.Path, "/")
	api := ""
	for _, candidate := range []string{"responses", "decisions", "chat/completions"} {
		if strings.HasSuffix(path, "/"+candidate) {
			api = candidate
			break
		}
	}
	if api == "" {
		return nil, fmt.Errorf("spend guard does not recognize API endpoint %q", path)
	}
	var data map[string]any
	if err = json.Unmarshal(body, &data); err != nil {
		return nil, err
	}
	// These are the priced synchronous text/image surfaces used by the
	// adapters. Unknown fields may introduce stored context or billable tools.
	allowed := map[string]bool{
		"model": true, "input": true, "messages": true, "questions": true,
		"store": true, "max_output_tokens": true, "max_tokens": true,
		"max_completion_tokens": true, "reasoning": true, "tools": true,
		"max_tool_calls": true, "service_tier": true, "temperature": true,
		"logprobs": true, "top_logprobs": true, "n": true,
		"text": true, "response_format": true,
	}
	for field := range data {
		if !allowed[field] {
			return nil, fmt.Errorf("spend guard cannot bound request field %s", field)
		}
	}
	model, _ := data["model"].(string)
	r := spend.Request{Model: model, Endpoint: api}
	if tier, exists := data["service_tier"]; exists && tier != "default" {
		return nil, fmt.Errorf("spend guard requires default service tier")
	}
	if n, exists := data["n"]; exists && n != float64(1) {
		return nil, fmt.Errorf("spend guard requires one completion")
	}
	if api != "decisions" {
		field := "max_output_tokens"
		if api == "chat/completions" {
			field = "max_completion_tokens"
			if _, exists := data[field]; !exists {
				field = "max_tokens"
			}
		}
		r.OutputTokens, err = positiveInteger(data[field])
		if err != nil || r.OutputTokens > 131072 {
			return nil, fmt.Errorf("spend guard requires a bounded %s (1..131072)", field)
		}
	}
	if r.StructuredOutput, err = boundFormat(api, data); err != nil {
		return nil, err
	}
	if list, exists := data["tools"]; exists {
		tools, ok := list.([]any)
		if !ok {
			return nil, fmt.Errorf("spend guard: invalid tools")
		}
		for _, raw := range tools {
			tool, ok := raw.(map[string]any)
			if !ok || tool["type"] != "web_search" || api != "responses" {
				return nil, fmt.Errorf("spend guard supports only bounded web_search tools")
			}
		}
		if len(tools) > 0 {
			r.WebSearchCalls, err = positiveInteger(data["max_tool_calls"])
			if err != nil || r.WebSearchCalls > 3 {
				return nil, fmt.Errorf("spend guard requires max_tool_calls in 1..3")
			}
		}
	}
	// UTF-8 bytes upper-bound text tokens. JSON framing is included too. A
	// request containing images reserves the full supported context envelope:
	// image tokenization has no verified smaller bound for these model versions.
	// Remote images could change before service fetch, so they are refused.
	images, err := boundImages(data)
	if err != nil {
		return nil, err
	}
	text, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	r.InputTokens = int64(len(text)) + 1024
	if r.InputTokens > 2_000_000 {
		return nil, fmt.Errorf("spend guard input bound exceeds 2000000 tokens")
	}
	if images > 0 {
		r.InputTokens = 2_000_000
	}
	// Hosted search may replay the growing context at each tool turn. Reserve
	// the full supported context envelope for each possible turn, not merely
	// the search fee or the tokens already visible in the outgoing request.
	if r.WebSearchCalls > 0 {
		r.InputTokens = (r.WebSearchCalls + 1) * 2_000_000
	}
	return guard.Reserve(ctx, r)
}

func pricedOrigin(u *url.URL) error {
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("spend guard requires an API URL without credentials, query, or fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "api.openai.com" && u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") {
		return nil
	}
	// Loopback is reserved for local compatible services and offline fixtures.
	// A remote gateway with a familiar model name need not use OpenAI's prices.
	if address := net.ParseIP(host); address != nil && address.IsLoopback() && (u.Scheme == "http" || u.Scheme == "https") {
		return nil
	}
	return fmt.Errorf("spend guard has no verified pricing for API origin %q", u.Host)
}

func positiveInteger(v any) (int64, error) {
	n, ok := v.(float64)
	if !ok || n <= 0 || n > 100_000_000 || n != float64(int64(n)) {
		return 0, fmt.Errorf("not a positive integer")
	}
	return int64(n), nil
}

func boundImages(v any) (int64, error) {
	var count int64
	switch value := v.(type) {
	case map[string]any:
		if kind, _ := value["type"].(string); kind == "input_file" || kind == "file" || kind == "input_audio" || kind == "audio" || kind == "video" || kind == "item_reference" {
			return 0, fmt.Errorf("spend guard cannot bound content type %s", kind)
		}
		if kind, _ := value["type"].(string); kind == "input_image" || kind == "image_url" {
			var source string
			switch raw := value["image_url"].(type) {
			case string:
				source = raw
			case map[string]any:
				source, _ = raw["url"].(string)
			}
			if !strings.HasPrefix(source, "data:image/") || !strings.Contains(source, ";base64,") {
				return 0, fmt.Errorf("spend guard requires inline base64 images")
			}
			value["image_url"] = "[bounded inline image]"
			count++
		}
		for _, child := range value {
			n, err := boundImages(child)
			if err != nil {
				return 0, err
			}
			count += n
		}
	case []any:
		for _, child := range value {
			n, err := boundImages(child)
			if err != nil {
				return 0, err
			}
			count += n
		}
	}
	return count, nil
}

// Missing, malformed, or partial usage intentionally leaves the reservation
// charged. Chat Completions and Responses/Decisions use different field names.
func settleResponse(ticket *spend.Ticket, body []byte) error {
	if ticket == nil {
		return nil
	}
	var response struct {
		Usage  map[string]json.RawMessage `json:"usage"`
		Output []struct {
			Type string `json:"type"`
		} `json:"output"`
	}
	if json.Unmarshal(body, &response) != nil || response.Usage == nil {
		return nil
	}
	read := func(names ...string) (int64, bool) {
		for _, name := range names {
			if raw, ok := response.Usage[name]; ok {
				var value int64
				if json.Unmarshal(raw, &value) == nil && string(raw) != "null" && value >= 0 {
					return value, true
				}
				return 0, false
			}
		}
		return 0, false
	}
	input, inOK := read("input_tokens", "prompt_tokens")
	output, outOK := read("output_tokens", "completion_tokens")
	if !inOK || !outOK {
		return nil
	}
	var searches int64
	for _, item := range response.Output {
		if item.Type == "web_search_call" {
			searches++
		}
	}
	return ticket.Settle(input, output, searches)
}
