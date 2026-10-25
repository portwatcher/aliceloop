package planner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
	"gopkg.in/yaml.v3"
)

type Planner struct {
	BaseURL, APIKey, Model string
	API, ReasoningEffort   string
	Client                 *http.Client
	OnUsage                func(transport.Usage)
}

type CompileOptions struct {
	BaseRecipe *recipe.Recipe
	Image      []byte
}

type CompilationNeedsInputError struct {
	Reason  string
	Missing []string
}

func (e *CompilationNeedsInputError) Error() string {
	message := "compile needs input: " + e.Reason
	if len(e.Missing) > 0 {
		message += " (" + strings.Join(e.Missing, "; ") + ")"
	}
	return message
}

func (p Planner) chat(ctx context.Context, messages []any, maxTokens int) (string, error) {
	if p.API == "responses" {
		return transport.ResponsesText(ctx, p.Client, p.BaseURL, p.APIKey, p.Model, p.ReasoningEffort, messages, maxTokens, p.OnUsage)
	}
	in := map[string]any{"model": p.Model, "messages": messages, "temperature": 0, "max_tokens": maxTokens}
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if e := transport.Post(ctx, p.Client, transport.ChatURL(p.BaseURL), p.APIKey, in, &out); e != nil {
		return "", e
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("planner returned no content")
	}
	if out.Choices[0].FinishReason == "length" {
		return "", fmt.Errorf("planner output was truncated; use a model with enough output capacity or a smaller task")
	}
	return out.Choices[0].Message.Content, nil
}
func clean(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
	}
	return strings.TrimSpace(text)
}
func (p Planner) Compile(ctx context.Context, prompt string) (*recipe.Recipe, error) {
	return p.CompileWithImage(ctx, prompt, nil)
}

func (p Planner) CompileWithImage(ctx context.Context, prompt string, png []byte) (*recipe.Recipe, error) {
	return p.CompileWithOptions(ctx, prompt, CompileOptions{Image: png})
}

func (p Planner) CompileWithOptions(ctx context.Context, prompt string, options CompileOptions) (*recipe.Recipe, error) {
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("prompt is empty")
	}
	var userContent any = prompt
	if len(options.Image) > 0 {
		userContent = []any{
			map[string]string{"type": "text", "text": prompt},
			map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(options.Image)}},
		}
	}
	messages := []any{map[string]string{"role": "system", "content": "You compile task descriptions to executable AliceLoop recipes. " + schemaGuide + playstyleGuide}}
	maxTokens := 8192
	if options.BaseRecipe != nil {
		if err := options.BaseRecipe.Validate(); err != nil {
			return nil, fmt.Errorf("invalid base recipe: %w", err)
		}
		base, err := yaml.Marshal(options.BaseRecipe)
		if err != nil {
			return nil, err
		}
		messages = append(messages, map[string]string{"role": "user", "content": "Existing validated recipe (reference data; preserve behavior not requested to change):\n" + string(base)})
		messages[0] = map[string]string{"role": "system", "content": "You adapt a calibrated AliceLoop recipe. " + schemaGuide + playstyleGuide + patchGuide}
	}
	messages = append(messages, map[string]any{"role": "user", "content": userContent})
	text, e := p.chat(ctx, messages, maxTokens)
	if e != nil {
		return nil, e
	}
	var clarification struct {
		NeedsUser bool     `json:"needs_user"`
		Reason    string   `json:"reason"`
		Missing   []string `json:"missing"`
	}
	if json.Unmarshal([]byte(clean(text)), &clarification) == nil && clarification.NeedsUser {
		return nil, &CompilationNeedsInputError{Reason: clarification.Reason, Missing: clarification.Missing}
	}
	if options.BaseRecipe != nil {
		return recipe.ApplyPatch(options.BaseRecipe, []byte(clean(text)))
	}
	r, e := recipe.Parse([]byte(clean(text)))
	if e != nil {
		return nil, fmt.Errorf("planner produced an invalid recipe: %w", e)
	}
	return r, nil
}
