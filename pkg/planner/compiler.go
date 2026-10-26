package planner

import (
	"context"
	"encoding/base64"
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
	// Clarifier lets the model ask the user before it compiles. Without one
	// the reply schema offers no questions: the model proceeds on recorded
	// assumptions.
	Clarifier clarify.Clarifier
	// MaxRounds bounds question rounds per compilation; zero means clarify.MaxRounds.
	MaxRounds int
	// MaxOutputTokens caps each API response, including question and repair rounds.
	// Zero preserves the default; other values must be in 1..MaxCompileOutputTokens.
	MaxOutputTokens int
	// ValidationRepairRounds permits bounded model repair of completed replies
	// that violate the output schema or fail recipe/patch validation. Zero
	// disables repair; valid values are 0..3. Its budget is independent of
	// clarification rounds and never resets.
	ValidationRepairRounds int
	// Attachments lists per-game data on the device. The model receives the
	// manifest only, never file contents.
	Attachments *Attachments
}

// Compilation is a validated recipe and the assumptions it rests on. The
// outer loop verifies each assumption on the device.
type Compilation struct {
	Recipe      *recipe.Recipe
	Assumptions []Assumption
}

// chat sends one request; webSearchCalls applies to Responses only.
func (p Planner) chat(ctx context.Context, messages []any, maxTokens, webSearchCalls int, format *transport.Format) (string, error) {
	text, _, err := p.chatCompletion(ctx, messages, maxTokens, webSearchCalls, format)
	return text, err
}

// chatCompletion retains completion metadata for opt-in validation repair.
// Legacy chat responses without a finish reason keep their one-pass behavior,
// but cannot authorize another request to repair an incomplete response.
// A non-nil format requests a strict structured reply.
func (p Planner) chatCompletion(ctx context.Context, messages []any, maxTokens, webSearchCalls int, format *transport.Format) (string, bool, error) {
	if p.API == "responses" {
		text, err := transport.ResponsesFormatted(ctx, p.Client, p.BaseURL, p.APIKey, p.Model, p.ReasoningEffort, messages, maxTokens, webSearchCalls, format, p.OnUsage)
		return text, err == nil, err
	}
	in := map[string]any{"model": p.Model, "messages": messages, "temperature": 0, "max_tokens": maxTokens}
	if format != nil {
		in["response_format"] = format.Chat()
	}
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
				Refusal string `json:"refusal"`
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
	if out.Choices[0].Message.Refusal != "" {
		return "", false, fmt.Errorf("planner refused the request: %s", out.Choices[0].Message.Refusal)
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

func (p Planner) Compile(ctx context.Context, prompt string) (*recipe.Recipe, error) {
	return p.CompileWithImage(ctx, prompt, nil)
}

func (p Planner) CompileWithImage(ctx context.Context, prompt string, png []byte) (*recipe.Recipe, error) {
	return p.CompileWithOptions(ctx, prompt, CompileOptions{Image: png})
}

func (p Planner) CompileWithOptions(ctx context.Context, prompt string, options CompileOptions) (*recipe.Recipe, error) {
	c, err := p.CompileTask(ctx, prompt, options)
	if err != nil {
		return nil, err
	}
	return c.Recipe, nil
}

// CompileTask compiles a task description. Every request carries a strict
// schema of the reply; the model asks questions only while a clarifier can
// answer them, and otherwise returns a result with its assumptions.
func (p Planner) CompileTask(ctx context.Context, prompt string, options CompileOptions) (*Compilation, error) {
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
	patch := options.BaseRecipe != nil
	if patch {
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
	if options.Attachments != nil {
		if err := options.Attachments.Validate(); err != nil {
			return nil, err
		}
		messages = append(messages, map[string]string{"role": "user", "content": options.Attachments.Manifest()})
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
	system += autonomyGuide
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
		// The question branch exists only while a person can still answer.
		contract, err := compileContract(patch, options.Clarifier != nil && round <= rounds)
		if err != nil {
			return nil, err
		}
		text, completed, e := p.chatCompletion(ctx, messages, maxTokens, searchCalls, contract.format)
		if e != nil {
			return nil, e
		}
		body := clean(text)
		out, e := contract.decode(body)
		if e == nil && out.AskUser != nil {
			ask := clarify.Request{Round: round, Reason: out.AskUser.Reason, Questions: out.AskUser.Questions}
			if err := ask.Validate(); err != nil {
				return nil, fmt.Errorf("planner produced an invalid clarification request: %w", err)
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
				reply += "\nNo rounds remain: return the result and record any remaining gaps in assumptions."
			}
			messages = append(messages, map[string]string{"role": "assistant", "content": body}, map[string]string{"role": "user", "content": reply})
			round++
			continue
		}
		var r *recipe.Recipe
		if e == nil {
			// Canonical JSON is YAML, so the recipe package's strict decoder,
			// defaults and validation apply unchanged.
			if patch {
				r, e = recipe.ApplyPatch(options.BaseRecipe, out.Result)
			} else if r, e = recipe.Parse(out.Result); e != nil {
				e = fmt.Errorf("planner produced an invalid recipe: %w", e)
			}
		}
		if e == nil && options.Attachments != nil {
			e = options.Attachments.CheckReferences(out.Result)
		}
		if e == nil {
			return &Compilation{Recipe: r, Assumptions: out.Assumptions}, nil
		}
		if !completed || repairs >= options.ValidationRepairRounds {
			return nil, e
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		repairs++
		messages = append(messages, map[string]string{"role": "assistant", "content": text}, map[string]string{
			"role": "user", "content": validationRepairMessage(e, repairs, options.ValidationRepairRounds, patch),
		})
	}
}
