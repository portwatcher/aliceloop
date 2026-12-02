package state

import (
	"fmt"
	"slices"
	"time"
)

// EffectSpec is what an action node should achieve (docs/state-design.md
// §4.6): within WithinMS of the node acting, Expect should hold on the
// state. When it does, the action had an effect; when the time runs out
// first, it had none, and agent.misses counts how many times in a row that
// node acted without one, so a decision can stop repeating it.
//
//	{"node": "MQ.Go", "within_ms": 4000, "expect": {"any": [{"field": "agent.moving", "is": true}, ...]}}
type EffectSpec struct {
	Node     string `json:"node"`
	WithinMS int    `json:"within_ms"`
	Expect   Cond   `json:"expect"`
}

// ProgressSpec is one kind of progress on the task: a field's change (an
// objective's text, OCR-tolerant: textMoved), decrease (a distance) or
// increase (a count), or a node that acted with its declared effect (a
// boss fight that ended with the boss gone, where the tracker shows no
// distance or count). agent.stalled_ms is the time since the last
// progress; StallSpec says when that is a stall.
type ProgressSpec struct {
	Field string `json:"field,omitempty"`
	On    string `json:"on,omitempty"` // change, decrease or increase
	Node  string `json:"node,omitempty"`
}

// The built-in fields every state has beside the declared ones, about the
// run's own actions: the last action node, its effect ("ok", "none",
// "pending", or "" when the node declares none), how many times in a row
// it acted without effect and in a row at all, the time since it acted and
// the time since the task last progressed; whether the task is stalled
// (StallSpec) and how many rungs of the recovery ladder ran on the stall.
const (
	AgentAction     = "agent.action"
	AgentEffect     = "agent.effect"
	AgentMisses     = "agent.misses"
	AgentRepeats    = "agent.repeats"
	AgentActionMS   = "agent.action_ms"
	AgentStalledMS  = "agent.stalled_ms"
	AgentStalled    = "agent.stalled"
	AgentStallLevel = "agent.stall_level"
)

var builtins = map[string]FieldSpec{
	AgentAction:     {Name: AgentAction, Type: TypeText},
	AgentEffect:     {Name: AgentEffect, Type: TypeEnum, Map: []TextMatch{{Value: "ok"}, {Value: "none"}, {Value: "pending"}}},
	AgentMisses:     {Name: AgentMisses, Type: TypeNumber},
	AgentRepeats:    {Name: AgentRepeats, Type: TypeNumber},
	AgentActionMS:   {Name: AgentActionMS, Type: TypeNumber},
	AgentStalledMS:  {Name: AgentStalledMS, Type: TypeNumber},
	AgentStalled:    {Name: AgentStalled, Type: TypeBool},
	AgentStallLevel: {Name: AgentStallLevel, Type: TypeNumber},
}

// withBuiltins is the declared fields and the built-in ones, for
// validating conditions.
func withBuiltins(fields map[string]FieldSpec) map[string]FieldSpec {
	out := make(map[string]FieldSpec, len(fields)+len(builtins))
	for k, v := range builtins {
		out[k] = v
	}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

func (s Spec) validateAgent(fields map[string]FieldSpec) error {
	all := withBuiltins(fields)
	nodes := map[string]bool{}
	for _, e := range s.Effects {
		if e.Node == "" || nodes[e.Node] {
			return fmt.Errorf("state effect: a node, at most once: %q", e.Node)
		}
		nodes[e.Node] = true
		if e.WithinMS < 100 || e.WithinMS > 600000 {
			return fmt.Errorf("state effect of %s: within_ms must be 100–600000", e.Node)
		}
		if err := e.Expect.validate(all, nil, true); err != nil {
			return fmt.Errorf("state effect of %s: %w", e.Node, err)
		}
	}
	for _, p := range s.Progress {
		if p.Node != "" {
			if p.Field != "" || p.On != "" || !nodes[p.Node] {
				return fmt.Errorf("state progress of node %s: a node alone, one with a declared effect", p.Node)
			}
			continue
		}
		f, ok := fields[p.Field]
		if !ok {
			return fmt.Errorf("state progress names %q, which is no declared field", p.Field)
		}
		numeric := f.Type == TypeNumber || f.Type == TypeGauge
		if !slices.Contains([]string{"change", "decrease", "increase"}, p.On) || p.On != "change" && !numeric {
			return fmt.Errorf("state progress of %s: on is change, or decrease or increase for a number", p.Field)
		}
	}
	return s.validateStall(fields)
}

// agentState is the record of the run's own actions.
type agentState struct {
	action   string
	actedAt  time.Time
	repeats  int
	effect   string
	expect   *EffectSpec
	deadline time.Time
	misses   map[string]int
	progress time.Time
	// anchors are the text progress fields' values at their last
	// progress; excused is the last frame the stall block excused, rung
	// the last rung of the ladder, level the rungs since progress and
	// rungs the resolvers that ran them.
	anchors map[string]string
	excused time.Time
	rung    time.Time
	level   int
	rungs   []string
}

// RecordAction notes that node acted at now: the last action, its repeat
// count, and the effect it should have, to be checked as frames come.
// Call it after the node's input was sent.
func (s *Store) RecordAction(node string, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := &s.agent
	if a.misses == nil {
		a.misses = map[string]int{}
	}
	s.settle(now)
	if node == a.action {
		a.repeats++
	} else {
		a.repeats = 1
	}
	a.action, a.actedAt, a.effect, a.expect = node, now, "", nil
	for i, e := range s.spec.Effects {
		if e.Node == node {
			a.expect, a.effect = &s.spec.Effects[i], "pending"
			a.deadline = now.Add(time.Duration(e.WithinMS) * time.Millisecond)
		}
	}
	if a.progress.IsZero() {
		a.progress = now
	}
}

// settle decides a pending effect: met, or out of time.
func (s *Store) settle(now time.Time) {
	a := &s.agent
	if a.expect == nil || a.effect != "pending" {
		return
	}
	if a.expect.Expect.eval(frameView{s: s, at: now}) == True {
		a.effect, a.misses[a.action] = "ok", 0
		for _, p := range s.spec.Progress {
			if p.Node != "" && p.Node == a.action {
				s.progress(now)
			}
		}
		return
	}
	if now.After(a.deadline) {
		a.effect = "none"
		a.misses[a.action]++
	}
}

// progressed notes progress when a progress field changed the right way on
// this frame.
func (s *Store) progressed(fr Frame, now time.Time) {
	if s.agent.progress.IsZero() {
		s.agent.progress = now
	}
	for _, p := range s.spec.Progress {
		c, ok := fr.Changes[p.Field]
		if p.Node != "" || !ok || c.To == "" {
			continue
		}
		if f := s.fields[p.Field]; p.On == "change" && f.spec.Type == TypeText {
			s.textProgress(p.Field, c.To, now)
			continue
		}
		if c.From == "" {
			continue
		}
		var from, to float64
		if p.On != "change" {
			f := s.fields[p.Field]
			to = f.Value.Num
			if _, err := fmt.Sscan(numberPart(c.From), &from); err != nil {
				continue
			}
		}
		if p.On == "change" || p.On == "decrease" && to < from || p.On == "increase" && to > from {
			s.progress(now)
		}
	}
}

// textProgress is progress when a text field reads another text than at
// its last progress; its first text only sets the anchor.
func (s *Store) textProgress(field, text string, now time.Time) {
	a := &s.agent
	if a.anchors == nil {
		a.anchors = map[string]string{}
	}
	anchor, ok := a.anchors[field]
	if ocrLetters(text) == "" || ok && !textMoved(anchor, text) {
		return
	}
	a.anchors[field] = text
	if ok {
		s.progress(now)
	}
}

// progress notes progress at now: the stall's ladder starts over.
func (s *Store) progress(now time.Time) {
	s.agent.progress, s.agent.level, s.agent.rungs = now, 0, nil
}

// numberPart is a formatted value's number: a gauge's current value.
func numberPart(v string) string {
	for i, r := range v {
		if r == '/' {
			return v[:i]
		}
	}
	return v
}

// builtin is a built-in field's state at now.
func (s *Store) builtin(name string, now time.Time) (*fieldState, bool) {
	spec, ok := builtins[name]
	if !ok {
		return nil, false
	}
	a := &s.agent
	f := &fieldState{spec: spec, has: true, Confirmed: now}
	f.spec.Estimate.HoldMS = 3600000
	// before the first action: no action, no effect, nothing missed, all
	// known; only the time since an action is not
	switch name {
	case AgentAction:
		f.Value.Text = a.action
	case AgentEffect:
		f.Value.Text = a.effect
	case AgentMisses:
		f.Value.Num = float64(a.misses[a.action])
	case AgentRepeats:
		f.Value.Num = float64(a.repeats)
	case AgentActionMS:
		f.Value.Num, f.has = float64(now.Sub(a.actedAt).Milliseconds()), a.action != ""
	case AgentStalledMS:
		f.Value.Num, f.has = float64(now.Sub(a.progress).Milliseconds()), !a.progress.IsZero()
	case AgentStalled:
		f.Value.Bool = s.stalled(now)
	case AgentStallLevel:
		f.Value.Num = float64(a.level)
	}
	f.Changed = a.actedAt
	return f, true
}
