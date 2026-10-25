package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Usage counts returned by the API, including reasoning in output tokens.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	InputDetails struct {
		CachedTokens     int `json:"cached_tokens"`
		CacheWriteTokens int `json:"cache_write_tokens"`
	} `json:"input_tokens_details"`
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
func ResponsesText(ctx context.Context, client *http.Client, base, key, model, effort string, messages []any, maxTokens int, usage func(Usage)) (string, error) {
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
	if usage != nil {
		usage(out.Usage)
	}
	if out.Status != "completed" {
		return "", fmt.Errorf("Responses output did not complete (status=%s)", out.Status)
	}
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
