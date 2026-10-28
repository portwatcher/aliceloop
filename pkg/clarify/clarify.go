// Package clarify lets a planner ask the user bounded questions before it
// returns a result, the way interactive coding agents request input. The
// same request and answer types serve a terminal prompt, a scripted answers
// file and a console broker.
package clarify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	MaxQuestions = 4
	MaxOptions   = 6
	// MaxRounds bounds how often one compilation may come back with questions.
	MaxRounds = 3
)

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Question is one item the planner cannot compile without. Options are
// suggestions; free text is always accepted, and an empty answer is a skip.
// Kind "path" asks for an existing file, such as a game's executable: a
// terminal re-prompts until the file exists, and a console offers a file
// picker.
type Question struct {
	ID          string   `json:"id"`
	Header      string   `json:"header,omitempty"`
	Question    string   `json:"question"`
	Options     []Option `json:"options,omitempty"`
	MultiSelect bool     `json:"multi_select,omitempty"`
	Kind        string   `json:"kind,omitempty"`
}

// KindPath is a question answered with the path of an existing file.
const KindPath = "path"

type Answer struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Text     string   `json:"text,omitempty"`
	Skipped  bool     `json:"skipped,omitempty"`
}

// Request is one round of questions. Round numbers start at 1 and let a web
// client submit answers for the round it actually displayed.
type Request struct {
	Round     int        `json:"round"`
	Reason    string     `json:"reason,omitempty"`
	Questions []Question `json:"questions"`
}

// Clarifier presents a request and blocks until the user answers, declines,
// or the context ends. A nil Clarifier means no user is reachable.
type Clarifier interface {
	Ask(ctx context.Context, req Request) ([]Answer, error)
}

// Validate rejects model output that could not be rendered or answered.
func (r Request) Validate() error {
	if len(r.Questions) == 0 || len(r.Questions) > MaxQuestions {
		return fmt.Errorf("clarification needs 1–%d questions", MaxQuestions)
	}
	if len(r.Reason) > 500 {
		return fmt.Errorf("clarification reason too long")
	}
	ids := map[string]bool{}
	for _, q := range r.Questions {
		if q.ID == "" || len(q.ID) > 64 || ids[q.ID] {
			return fmt.Errorf("invalid or duplicate question ID %q", q.ID)
		}
		ids[q.ID] = true
		if strings.TrimSpace(q.Question) == "" || len(q.Question) > 1000 {
			return fmt.Errorf("question %s needs 1–1000 characters", q.ID)
		}
		if len(q.Header) > 40 {
			return fmt.Errorf("question %s header too long", q.ID)
		}
		if q.Kind != "" && q.Kind != KindPath {
			return fmt.Errorf("question %s has unknown kind %q", q.ID, q.Kind)
		}
		if len(q.Options) > MaxOptions {
			return fmt.Errorf("question %s has more than %d options", q.ID, MaxOptions)
		}
		labels := map[string]bool{}
		for _, o := range q.Options {
			if strings.TrimSpace(o.Label) == "" || len(o.Label) > 200 || labels[o.Label] {
				return fmt.Errorf("question %s has an empty, long, or duplicate option", q.ID)
			}
			labels[o.Label] = true
			if len(o.Description) > 500 {
				return fmt.Errorf("question %s option description too long", q.ID)
			}
		}
	}
	return nil
}

// Normalize returns exactly one answer per question, in question order.
// Unknown IDs are dropped, empty answers become skips, and selections that
// do not match an option are kept as free text.
func Normalize(req Request, answers []Answer) []Answer {
	byID := map[string]Answer{}
	for _, a := range answers {
		byID[a.ID] = a
	}
	out := make([]Answer, 0, len(req.Questions))
	for _, q := range req.Questions {
		a, ok := byID[q.ID]
		a.ID = q.ID
		if !ok {
			out = append(out, Answer{ID: q.ID, Skipped: true})
			continue
		}
		var selected, unmatched []string
		for _, s := range a.Selected {
			if matchOption(q, s) {
				selected = append(selected, s)
			} else if strings.TrimSpace(s) != "" {
				unmatched = append(unmatched, strings.TrimSpace(s))
			}
		}
		if !q.MultiSelect && len(selected) > 1 {
			selected = selected[:1]
		}
		text := strings.TrimSpace(a.Text)
		if len(unmatched) > 0 {
			text = strings.TrimSpace(strings.Join(append(unmatched, text), " "))
		}
		a.Selected, a.Text = selected, text
		a.Skipped = a.Skipped || (len(selected) == 0 && text == "")
		if a.Skipped {
			a.Selected, a.Text = nil, ""
		}
		out = append(out, a)
	}
	return out
}

func matchOption(q Question, label string) bool {
	for _, o := range q.Options {
		if o.Label == label {
			return true
		}
	}
	return false
}

// FormatAnswers renders a round's answers as the user message the planner
// receives on the next turn.
func FormatAnswers(req Request, answers []Answer) string {
	b, _ := json.Marshal(Normalize(req, answers))
	return fmt.Sprintf("Clarification answers (round %d), JSON: %s\nA skipped question was declined by the user: do not ask it again. If the result depends on it, assume a conservative value and record it in assumptions.", req.Round, b)
}

// Scripted answers from a prepared map, for files passed on the command line,
// automation, and tests. Questions without an entry are skipped.
type Scripted struct {
	Answers map[string]Answer
}

func (s Scripted) Ask(_ context.Context, req Request) ([]Answer, error) {
	answers := make([]Answer, 0, len(req.Questions))
	for _, q := range req.Questions {
		if a, ok := s.Answers[q.ID]; ok {
			a.ID = q.ID
			answers = append(answers, a)
		}
	}
	return Normalize(req, answers), nil
}

// ParseAnswers accepts either a JSON array of answers or an object keyed by
// question ID whose values are a string, a list of option labels, or an
// answer object.
func ParseAnswers(data []byte) (map[string]Answer, error) {
	out := map[string]Answer{}
	var list []Answer
	if err := json.Unmarshal(data, &list); err == nil {
		for _, a := range list {
			if a.ID == "" {
				return nil, fmt.Errorf("answer without id")
			}
			out[a.ID] = a
		}
		return out, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("answers must be a JSON array or object: %w", err)
	}
	for id, raw := range object {
		var text string
		var labels []string
		var answer Answer
		switch {
		case json.Unmarshal(raw, &text) == nil:
			answer = Answer{Text: text}
		case json.Unmarshal(raw, &labels) == nil:
			answer = Answer{Selected: labels}
		case json.Unmarshal(raw, &answer) == nil:
		default:
			return nil, fmt.Errorf("answer %s has an unsupported shape", id)
		}
		answer.ID = id
		out[id] = answer
	}
	return out, nil
}
