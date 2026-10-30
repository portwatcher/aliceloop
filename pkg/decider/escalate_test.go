package decider

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/nav"
)

// fixed answers one id at a probability, recording the choices it saw.
type fixed struct {
	name  string
	id    string
	p     float64
	err   error
	seen  [][]string
	calls int
}

func (f *fixed) Name() string { return f.name }
func (f *fixed) RankChoices(_ context.Context, _, _ string, choices []nav.Choice) ([]ScoredChoice, error) {
	f.calls++
	var ids []string
	for _, c := range choices {
		ids = append(ids, c.ID)
	}
	f.seen = append(f.seen, ids)
	if f.err != nil {
		return nil, f.err
	}
	out := []ScoredChoice{{ChoiceID: f.id, Probability: f.p}}
	rest := (1 - f.p) / float64(len(choices)-1)
	for _, c := range choices {
		if c.ID != f.id {
			out = append(out, ScoredChoice{ChoiceID: c.ID, Probability: rest})
		}
	}
	return Normalize(out, choices)
}

func TestEscalatingKeepsAConfidentFirstAnswer(t *testing.T) {
	first, then := &fixed{name: "jev", id: "turn_right", p: 0.9}, &fixed{name: "llm", id: "move_forward_probe", p: 1}
	e := &Escalating{First: first, Then: then}
	scores, err := e.RankChoices(context.Background(), `{}`, "", candidates)
	if err != nil || scores[0].ChoiceID != "turn_right" || then.calls != 0 || e.Escalations() != 0 || len(scores) != 2 {
		t.Fatalf("scores %v err %v then %d", scores, err, then.calls)
	}
	if strings.Join(first.seen[0], ",") != "move_forward_probe,turn_right,escalate" {
		t.Fatalf("first saw %v", first.seen[0])
	}
	if e.Name() != "jev→llm" {
		t.Fatal(e.Name())
	}
}

func TestEscalatingHandsOverOnEscalateLowConfidenceAndFailure(t *testing.T) {
	var reasons []string
	for name, first := range map[string]*fixed{
		"chose escalate": {name: "jev", id: Escalate, p: 0.8},
		"low confidence": {name: "jev", id: "turn_right", p: 0.4},
		"failed":         {name: "jev", err: errors.New("429")},
	} {
		then := &fixed{name: "llm", id: "move_forward_probe", p: 1}
		e := &Escalating{First: first, Then: then, OnEscalate: func(why string) { reasons = append(reasons, name+": "+why) }}
		scores, err := e.RankChoices(context.Background(), `{}`, "", candidates)
		if err != nil || scores[0].ChoiceID != "move_forward_probe" || then.calls != 1 || e.Escalations() != 1 {
			t.Fatalf("%s: scores %v err %v then %d", name, scores, err, then.calls)
		}
		if strings.Join(then.seen[0], ",") != "move_forward_probe,turn_right" {
			t.Fatalf("%s: then saw %v", name, then.seen[0])
		}
	}
	if len(reasons) != 3 {
		t.Fatal(reasons)
	}
	// Then's failure is the caller's error, with the escalation reason.
	e := &Escalating{First: &fixed{name: "jev", id: Escalate, p: 1}, Then: &fixed{name: "llm", err: errors.New("capped")}}
	if _, err := e.RankChoices(context.Background(), `{}`, "", candidates); err == nil || !strings.Contains(err.Error(), "chose to escalate") || !strings.Contains(err.Error(), "capped") {
		t.Fatalf("then failed: %v", err)
	}
	reserved := []nav.Choice{{ID: "a", Description: "a"}, {ID: Escalate, Description: "b"}}
	if _, err := e.RankChoices(context.Background(), `{}`, "", reserved); err == nil {
		t.Fatal("the escalate id is reserved")
	}
}
