package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// FunctionTool is one function a tool-use model may call. Parameters is a
// strict JSON schema, pre-rendered so its property order survives.
type FunctionTool struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ToolCall is one function call of a model reply. Arguments is the JSON
// text the model wrote; the caller validates it.
type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// TurnImage is an inline image of a user message: a data URL and the text
// that names it for the model.
type TurnImage struct {
	Label   string
	DataURL string
	Detail  string // Optional vision detail (e.g. "high" for small CAPTCHA text).
}

// TurnMessage is one message of a tool-use conversation, independent of
// the API: a user message (text and images), an assistant message (text
// and the calls it made), or the result of one call (Role "tool").
type TurnMessage struct {
	Role   string
	Text   string
	Images []TurnImage
	Calls  []ToolCall
	CallID string
}

// TurnRequest is one request of a tool-use loop.
type TurnRequest struct {
	Model, Effort   string
	System          string
	Messages        []TurnMessage
	Tools           []FunctionTool
	MaxOutputTokens int
}

// Turner answers one tool-use request: the HTTP adapters below through
// ResponsesTurn or ChatTurn, or a coding agent's CLI (pkg/agentcli).
type Turner interface {
	Turn(ctx context.Context, req TurnRequest) (TurnReply, error)
}

// TurnReply is the model's text and calls. Usage is reported even when the
// reply is unusable, so the caller's accounting stays complete.
type TurnReply struct {
	Text  string
	Calls []ToolCall
	Usage Usage
}

// ResponsesTurn sends one tool-use request to the Responses API: function
// tools with strict schemas, parallel calls allowed, nothing stored. Calls
// and their outputs travel as function_call and function_call_output
// items; images as input_image parts of user messages.
func ResponsesTurn(ctx context.Context, client *http.Client, base, key string, req TurnRequest) (TurnReply, error) {
	input := []any{map[string]any{"role": "system", "content": req.System}}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			parts := []any{map[string]string{"type": "input_text", "text": m.Text}}
			for _, img := range m.Images {
				part := map[string]string{"type": "input_image", "image_url": img.DataURL}
				if img.Detail != "" {
					part["detail"] = img.Detail
				}
				parts = append(parts, map[string]string{"type": "input_text", "text": img.Label}, part)
			}
			input = append(input, map[string]any{"role": "user", "content": parts})
		case "assistant":
			if m.Text != "" {
				input = append(input, map[string]any{"role": "assistant", "content": m.Text})
			}
			for _, c := range m.Calls {
				input = append(input, map[string]any{"type": "function_call", "call_id": c.ID, "name": c.Name, "arguments": c.Arguments})
			}
		case "tool":
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.CallID, "output": m.Text})
		default:
			return TurnReply{}, fmt.Errorf("unsupported message role %q", m.Role)
		}
	}
	tools := make([]any, len(req.Tools))
	for i, t := range req.Tools {
		tools[i] = map[string]any{"type": "function", "name": t.Name, "description": t.Description, "parameters": t.Parameters, "strict": true}
	}
	in := map[string]any{"model": req.Model, "input": input, "store": false, "max_output_tokens": req.MaxOutputTokens,
		"tools": tools, "tool_choice": "auto", "parallel_tool_calls": true}
	if req.Effort != "" {
		in["reasoning"] = map[string]string{"effort": req.Effort}
	}
	var out struct {
		Status string `json:"status"`
		Usage  Usage  `json:"usage"`
		Output []struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := Post(ctx, client, EndpointURL(base, "responses"), key, in, &out); err != nil {
		return TurnReply{}, err
	}
	reply := TurnReply{Usage: out.Usage}
	if out.Status != "completed" {
		return reply, fmt.Errorf("Responses output did not complete (status=%s)", out.Status)
	}
	var text strings.Builder
	for _, item := range out.Output {
		switch item.Type {
		case "function_call":
			reply.Calls = append(reply.Calls, ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments})
		case "message":
			for _, part := range item.Content {
				if part.Type == "refusal" {
					return reply, fmt.Errorf("Responses refused the request")
				}
				if part.Type == "output_text" {
					text.WriteString(part.Text)
				}
			}
		}
	}
	reply.Text = text.String()
	return reply, nil
}

// ChatTurn sends one tool-use request to Chat Completions: function tools
// with strict schemas, assistant tool_calls and tool messages, images as
// image_url parts of user messages.
func ChatTurn(ctx context.Context, client *http.Client, base, key string, req TurnRequest) (TurnReply, error) {
	messages := []any{map[string]any{"role": "system", "content": req.System}}
	for _, m := range req.Messages {
		switch m.Role {
		case "user":
			parts := []any{map[string]string{"type": "text", "text": m.Text}}
			for _, img := range m.Images {
				part := map[string]string{"url": img.DataURL}
				if img.Detail != "" {
					part["detail"] = img.Detail
				}
				parts = append(parts, map[string]string{"type": "text", "text": img.Label}, map[string]any{"type": "image_url", "image_url": part})
			}
			messages = append(messages, map[string]any{"role": "user", "content": parts})
		case "assistant":
			msg := map[string]any{"role": "assistant", "content": m.Text}
			if len(m.Calls) > 0 {
				calls := make([]any, len(m.Calls))
				for i, c := range m.Calls {
					calls[i] = map[string]any{"id": c.ID, "type": "function", "function": map[string]string{"name": c.Name, "arguments": c.Arguments}}
				}
				msg["tool_calls"] = calls
			}
			messages = append(messages, msg)
		case "tool":
			messages = append(messages, map[string]any{"role": "tool", "tool_call_id": m.CallID, "content": m.Text})
		default:
			return TurnReply{}, fmt.Errorf("unsupported message role %q", m.Role)
		}
	}
	tools := make([]any, len(req.Tools))
	for i, t := range req.Tools {
		tools[i] = map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Parameters, "strict": true}}
	}
	in := map[string]any{"model": req.Model, "messages": messages, "max_completion_tokens": req.MaxOutputTokens,
		"tools": tools, "tool_choice": "auto", "parallel_tool_calls": true}
	var out struct {
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   string `json:"content"`
				Refusal   string `json:"refusal"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := Post(ctx, client, ChatURL(base), key, in, &out); err != nil {
		return TurnReply{}, err
	}
	reply := TurnReply{}
	reply.Usage.InputTokens, reply.Usage.OutputTokens = out.Usage.PromptTokens, out.Usage.CompletionTokens
	if len(out.Choices) == 0 {
		return reply, fmt.Errorf("chat completion returned no choice")
	}
	choice := out.Choices[0]
	switch {
	case choice.FinishReason == "length":
		return reply, fmt.Errorf("chat completion was truncated at the output limit")
	case choice.Message.Refusal != "":
		return reply, fmt.Errorf("chat completion refused the request")
	}
	reply.Text = choice.Message.Content
	for _, c := range choice.Message.ToolCalls {
		reply.Calls = append(reply.Calls, ToolCall{ID: c.ID, Name: c.Function.Name, Arguments: c.Function.Arguments})
	}
	return reply, nil
}
