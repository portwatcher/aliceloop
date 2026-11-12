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

// ProgressSpec names a field whose change is progress on the task: any
// change of an objective's text, a distance's decrease, a count's
// increase. agent.stalled_ms is the time since the last progress.
type ProgressSpec struct {
	Field string `json:"field"`
	On    string `json:"on"` // change, decrease or increase
}

// The built-in fields every state has beside the declared ones, about the
// run's own actions: the last action node, its effect ("ok", "none",
// "pending", or "" when the node declares none), how many times in a row
// it acted without effect and in a row at all, the time since it acted and
// the time since the task last progressed.
const (
	AgentAction    = "agent.action"
	AgentEffect    = "agent.effect"
	AgentMisses    = "agent.misses"
	AgentRepeats   = "agent.repeats"
	AgentActionMS  = "agent.action_ms"
	AgentStalledMS = "agent.stalled_ms"
)

var builtins = map[string]FieldSpec{
	AgentAction:    {Name: AgentAction, Type: TypeText},
	AgentEffect:    {Name: AgentEffect, Type: TypeEnum, Map: []TextMatch{{Value: "ok"}, {Value: "none"}, {Value: "pending"}}},
	AgentMisses:    {Name: AgentMisses, Type: TypeNumber},
	AgentRepeats:   {Name: AgentRepeats, Type: TypeNumber},
	AgentActionMS:  {Name: AgentActionMS, Type: TypeNumber},
	AgentStalledMS: {Name: AgentStalledMS, Type: TypeNumber},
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
		f, ok := fields[p.Field]
		if !ok {
			return fmt.Errorf("state progress names %q, which is no declared field", p.Field)
		}
		numeric := f.Type == TypeNumber || f.Type == TypeGauge
		if !slices.Contains([]string{"change", "decrease", "increase"}, p.On) || p.On != "change" && !numeric {
			return fmt.Errorf("state progress of %s: on is change, or decrease or increase for a number", p.Field)
		}
	}
	return nil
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
		if !ok || c.To == "" || c.From == "" {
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
			s.agent.progress = now
		}
	}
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
	}
	f.Changed = a.actedAt
	return f, true
}
