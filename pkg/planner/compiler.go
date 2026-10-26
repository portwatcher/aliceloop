package planner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
	"gopkg.in/yaml.v3"
)

type Planner struct {
	BaseURL, APIKey, Model string
	API, ReasoningEffort   string
	// WebSearch lets compile requests look up public game facts with the
	// hosted web_search tool. Only the Responses API carries the tool, and
	// recovery never searches.
	WebSearch bool
	Client    *http.Client
	OnUsage   func(transport.Usage)
}

// MaxWebSearchCalls caps searches per compile request, including question and
// opt-in validation-repair rounds.
const MaxWebSearchCalls = 3

const (
	DefaultCompileMaxOutputTokens = 8192
	MaxCompileOutputTokens        = 131072
	MaxValidationRepairRounds     = 3
)

func (p Planner) searches() bool { return p.WebSearch && p.API == "responses" }

type CompileOptions struct {
	BaseRecipe *recipe.Recipe
	Image      []byte
	// Clarifier lets the model ask the user before it compiles. Without one, a
	// clarification request ends compilation with CompilationNeedsInputError.
	Clarifier clarify.Clarifier
	// MaxRounds bounds question rounds per compilation; zero means clarify.MaxRounds.
	MaxRounds int
	// MaxOutputTokens caps each API response, including question and repair rounds.
	// Zero preserves the default; other values must be in 1..MaxCompileOutputTokens.
	MaxOutputTokens int
	// ValidationRepairRounds permits bounded model repair of invalid completed
	// recipe/patch responses. Zero disables repair; valid values are 0..3.
	// Its budget is independent of clarification rounds and never resets.
	ValidationRepairRounds int
}

type CompilationNeedsInputError struct {
	Reason    string
	Missing   []string
	Questions []clarify.Question
}

func (e *CompilationNeedsInputError) Error() string {
	message := "compile needs input: " + e.Reason
	if len(e.Missing) > 0 {
		message += " (" + strings.Join(e.Missing, "; ") + ")"
	}
	return message
}

// chat sends one request; webSearchCalls applies to Responses only.
func (p Planner) chat(ctx context.Context, messages []any, maxTokens, webSearchCalls int) (string, error) {
	text, _, err := p.chatCompletion(ctx, messages, maxTokens, webSearchCalls)
	return text, err
}

// chatCompletion retains completion metadata for opt-in validation repair.
// Legacy chat responses without a finish reason keep their one-pass behavior,
// but cannot authorize another request to repair an incomplete response.
func (p Planner) chatCompletion(ctx context.Context, messages []any, maxTokens, webSearchCalls int) (string, bool, error) {
	if p.API == "responses" {
		text, err := transport.ResponsesText(ctx, p.Client, p.BaseURL, p.APIKey, p.Model, p.ReasoningEffort, messages, maxTokens, webSearchCalls, p.OnUsage)
		return text, err == nil, err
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
		return "", false, e
	}
	if len(out.Choices) == 0 {
		return "", false, fmt.Errorf("planner returned no content")
	}
	if out.Choices[0].FinishReason == "length" {
		return "", false, fmt.Errorf("planner output was truncated; use a model with enough output capacity or a smaller task")
	}
	return out.Choices[0].Message.Content, out.Choices[0].FinishReason == "stop", nil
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

// parseAsk recognizes the model's question round. Recipe YAML and the
// needs_user JSON both fall through.
func parseAsk(body string) (clarify.Request, bool) {
	var wrapper struct {
		Ask *clarify.Request `json:"ask_user"`
	}
	if json.Unmarshal([]byte(body), &wrapper) != nil || wrapper.Ask == nil {
		return clarify.Request{}, false
	}
	return *wrapper.Ask, true
}

func (p Planner) Compile(ctx context.Context, prompt string) (*recipe.Recipe, error) {
	return p.CompileWithImage(ctx, prompt, nil)
}

func (p Planner) CompileWithImage(ctx context.Context, prompt string, png []byte) (*recipe.Recipe, error) {
	return p.CompileWithOptions(ctx, prompt, CompileOptions{Image: png})
}

func (p Planner) CompileWithOptions(ctx context.Context, prompt string, options CompileOptions) (*recipe.Recipe, error) {
	if options.ValidationRepairRounds < 0 || options.ValidationRepairRounds > MaxValidationRepairRounds {
		return nil, fmt.Errorf("compile validation repair rounds must be in 0..%d", MaxValidationRepairRounds)
	}
	maxTokens := options.MaxOutputTokens
	if maxTokens == 0 {
		maxTokens = DefaultCompileMaxOutputTokens
	}
	if maxTokens < 1 || maxTokens > MaxCompileOutputTokens {
		return nil, fmt.Errorf("compile max output tokens must be in 1..%d", MaxCompileOutputTokens)
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("prompt is empty")
	}
	parts := []any{map[string]string{"type": "text", "text": prompt}}
	if len(options.Image) > 0 {
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(options.Image)}})
	}
	system := "You compile task descriptions to executable AliceLoop recipes. " + schemaGuide + playstyleGuide
	messages := []any{nil}
	var userContent any = prompt
	if len(parts) > 1 {
		userContent = parts
	}
	if options.BaseRecipe != nil {
		if err := options.BaseRecipe.Validate(); err != nil {
			return nil, fmt.Errorf("invalid base recipe: %w", err)
		}
		base, err := yaml.Marshal(options.BaseRecipe)
		if err != nil {
			return nil, err
		}
		messages = append(messages, map[string]string{"role": "user", "content": "Existing validated recipe (reference data; preserve behavior not requested to change):\n" + string(base)})
		system = "You adapt a calibrated AliceLoop recipe. " + schemaGuide + playstyleGuide + patchGuide
	}
	searchCalls := 0
	if p.searches() {
		searchCalls = MaxWebSearchCalls
	}
	if options.Clarifier != nil {
		system += clarifyGuide(searchCalls > 0)
	}
	if searchCalls > 0 {
		system += webSearchGuide
	}
	messages[0] = map[string]string{"role": "system", "content": system}
	messages = append(messages, map[string]any{"role": "user", "content": userContent})
	rounds := options.MaxRounds
	if rounds <= 0 {
		rounds = clarify.MaxRounds
	}
	round, repairs := 1, 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		text, completed, e := p.chatCompletion(ctx, messages, maxTokens, searchCalls)
		if e != nil {
			return nil, e
		}
		body := clean(text)
		if ask, ok := parseAsk(body); ok {
			if err := ask.Validate(); err != nil {
				return nil, fmt.Errorf("planner produced an invalid clarification request: %w", err)
			}
			ask.Round = round
			if options.Clarifier == nil || round > rounds {
				return nil, &CompilationNeedsInputError{Reason: ask.Reason, Missing: ask.Missing(), Questions: ask.Questions}
			}
			answers, err := options.Clarifier.Ask(ctx, ask)
			if err != nil {
				return nil, fmt.Errorf("clarification: %w", err)
			}
			// The exchange stays in the same conversation, like a tool call
			// and its result, so the final recipe reflects every answer.
			reply := clarify.FormatAnswers(ask, answers)
			if remaining := rounds - round; remaining > 0 {
				reply += fmt.Sprintf("\nRounds remaining: %d. Ask again if the user could still fill a gap from memory.", remaining)
			} else {
				reply += "\nNo rounds remain: return the recipe YAML (or patch) or the needs_user JSON."
			}
			messages = append(messages, map[string]string{"role": "assistant", "content": body}, map[string]string{"role": "user", "content": reply})
			round++
			continue
		}
		var clarification struct {
			NeedsUser bool     `json:"needs_user"`
			Reason    string   `json:"reason"`
			Missing   []string `json:"missing"`
		}
		if json.Unmarshal([]byte(body), &clarification) == nil && clarification.NeedsUser {
			return nil, &CompilationNeedsInputError{Reason: clarification.Reason, Missing: clarification.Missing}
		}
		var r *recipe.Recipe
		if options.BaseRecipe != nil {
			r, e = recipe.ApplyPatch(options.BaseRecipe, []byte(body))
		} else {
			r, e = recipe.Parse([]byte(body))
		}
		if e == nil {
			return r, nil
		}
		if !completed || repairs >= options.ValidationRepairRounds {
			if options.BaseRecipe != nil {
				return nil, e
			}
			return nil, fmt.Errorf("planner produced an invalid recipe: %w", e)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		repairs++
		messages = append(messages, map[string]string{"role": "assistant", "content": text}, map[string]string{
			"role": "user", "content": validationRepairMessage(e, repairs, options.ValidationRepairRounds, options.BaseRecipe != nil),
		})
	}
}
