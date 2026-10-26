package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Usage counts returned by the API, including reasoning in output tokens.
// WebSearchCalls counts the response's web_search_call items, which are billed
// per call apart from tokens.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	InputDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
	WebSearchCalls int `json:"-"`
}

// UsageTotal sums Usage over the requests of one job, such as a compilation
// with question rounds, so the caller can report what the job spent.
type UsageTotal struct {
	Requests int
	Usage
}

func (t *UsageTotal) Add(u Usage) {
	t.Requests++
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.InputDetails.CachedTokens += u.InputDetails.CachedTokens
	t.InputDetails.CacheWriteTokens += u.InputDetails.CacheWriteTokens
	t.WebSearchCalls += u.WebSearchCalls
}

func (t UsageTotal) String() string {
	return fmt.Sprintf("requests %d, input tokens %d (cached %d), output tokens %d, web searches %d", t.Requests, t.InputTokens, t.InputDetails.CachedTokens, t.OutputTokens, t.WebSearchCalls)
}

func EndpointURL(base, endpoint string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/"+endpoint) {
		return base
	}
	return base + "/" + endpoint
}

// ResponsesText converts the text/image chat messages used by the planner and
// OCR recognizer to Responses input. It deliberately omits sampling/logprob
// parameters, which reasoning models such as Astra do not accept.
// webSearchCalls above zero attaches the hosted web_search tool and caps the
// built-in tool calls of the response at that number; the API ignores further
// attempts. Zero sends no tools.
func ResponsesText(ctx context.Context, client *http.Client, base, key, model, effort string, messages []any, maxTokens, webSearchCalls int, usage func(Usage)) (string, error) {
	return ResponsesFormatted(ctx, client, base, key, model, effort, messages, maxTokens, webSearchCalls, nil, usage)
}

// ResponsesFormatted is ResponsesText with an optional structured output
// format; a nil format requests plain text.
func ResponsesFormatted(ctx context.Context, client *http.Client, base, key, model, effort string, messages []any, maxTokens, webSearchCalls int, format *Format, usage func(Usage)) (string, error) {
	b, err := json.Marshal(messages)
	if err != nil {
		return "", err
	}
	var parsed []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err = json.Unmarshal(b, &parsed); err != nil {
		return "", err
	}
	input := make([]any, 0, len(parsed))
	for _, message := range parsed {
		var text string
		var content any
		if json.Unmarshal(message.Content, &text) == nil {
			content = text
		} else {
			var parts []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if err = json.Unmarshal(message.Content, &parts); err != nil {
				return "", err
			}
			converted := make([]any, 0, len(parts))
			for _, part := range parts {
				switch part.Type {
				case "text":
					converted = append(converted, map[string]string{"type": "input_text", "text": part.Text})
				case "image_url":
					converted = append(converted, map[string]string{"type": "input_image", "image_url": part.ImageURL.URL})
				default:
					return "", fmt.Errorf("unsupported Responses content type")
				}
			}
			content = converted
		}
		input = append(input, map[string]any{"role": message.Role, "content": content})
	}
	in := map[string]any{"model": model, "input": input, "store": false, "max_output_tokens": maxTokens}
	if effort != "" {
		in["reasoning"] = map[string]string{"effort": effort}
	}
	if format != nil {
		in["text"] = format.responses()
	}
	if webSearchCalls > 0 {
		in["tools"] = []any{map[string]string{"type": "web_search"}}
		in["max_tool_calls"] = webSearchCalls
	}
	var out struct {
		Status string `json:"status"`
		Usage  Usage  `json:"usage"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err = Post(ctx, client, EndpointURL(base, "responses"), key, in, &out); err != nil {
		return "", err
	}
	for _, item := range out.Output {
		if item.Type == "web_search_call" {
			out.Usage.WebSearchCalls++
		}
	}
	if usage != nil {
		usage(out.Usage)
	}
	if out.Status != "completed" {
		return "", fmt.Errorf("Responses output did not complete (status=%s)", out.Status)
	}
	// Search calls and reasoning precede the message; only message text counts.
	var text strings.Builder
	for _, item := range out.Output {
		if item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			if part.Type == "refusal" {
				return "", fmt.Errorf("Responses refused the request")
			}
			if part.Type == "output_text" {
				text.WriteString(part.Text)
			}
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", fmt.Errorf("Responses returned no text")
	}
	return text.String(), nil
}
