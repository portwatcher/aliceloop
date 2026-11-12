// Package rehearse runs a recipe against a video instead of the game: each
// sampled frame is given to the recipe's dispatch node, the state it would
// take and that state's action are written down, and a model that looks at
// the same frame scores whether that was the right thing to do. Frames
// scored under a threshold are what the next revision of the recipe has to
// fix; a rehearsal after it reuses the scores of the decisions that did
// not change, so the loop of rehearse, fix and rehearse again needs
// neither the game nor a person playing it.
//
// A rehearsal is open-loop: the video does not answer what the recipe
// would have pressed. It tests what the recipe sees and chooses on a
// frame, not whether a run would get through.
package rehearse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Frame is one sampled frame: its time in the video (seconds) and file.
type Frame struct {
	T    float64
	Path string
}

// Result is one recipe node's recognition on a frame.
type Result struct {
	Node  string
	Hit   bool
	Error string
}

// Tester runs the named recipe nodes' recognitions on a frame, as a run's
// pipeline does.
type Tester func(ctx context.Context, img image.Image, names []string) ([]Result, error)

// Decision is what the recipe does with one frame.
type Decision struct {
	T     float64 `json:"t"`
	Frame string  `json:"frame"`
	// State is the first candidate of the dispatch node whose recognition
	// hit ("" when none did); Action says what that node then does.
	State  string `json:"state"`
	Action string `json:"action,omitempty"`
	// Missed are the candidates tried before it; Also the later ones whose
	// recognition hit as well (the order of the dispatch decided between
	// them); Errors what a node's recognition reported.
	Missed []string          `json:"missed,omitempty"`
	Also   []string          `json:"also,omitempty"`
	Errors map[string]string `json:"errors,omitempty"`
	MS     float64           `json:"ms"`
	// Facts are the recipe's state fields known after this frame updated
	// the state (docs/state-design.md), Readings what the state's readings
	// returned on it (only those read on this frame) and Rejected the
	// observations an estimator refused; empty without a state block.
	Facts    map[string]string    `json:"facts,omitempty"`
	Readings map[string]state.Raw `json:"readings,omitempty"`
	Rejected map[string]string    `json:"rejected,omitempty"`
}

// Key identifies a decision for a frame time: a later rehearsal that
// decides the same on the same frame needs no new judgment.
func (d Decision) Key() string { return fmt.Sprintf("%.3f|%s|%s", d.T, d.State, d.Action) }

// Plan is the dispatch a rehearsal asks about: the node whose next list is
// tried in order on every frame, and what each candidate does.
type Plan struct {
	Dispatch   string
	Candidates []Candidate
}

// Candidate is one state of the dispatch.
type Candidate struct {
	Node string `json:"node"`
	// Needs are the recognitions the state rests on; Action what it does.
	Needs  string `json:"needs,omitempty"`
	Action string `json:"action"`
}

// NewPlan reads the dispatch node's candidates from the recipe. dispatch
// "" is the recipe's entry.
func NewPlan(r recipe.Recipe, dispatch string) (Plan, error) {
	if dispatch == "" {
		dispatch = r.Entry
	}
	nodes := map[string]recipe.Node{}
	for _, n := range r.Nodes {
		nodes[n.Name] = n
	}
	d, ok := nodes[dispatch]
	if !ok {
		return Plan{}, fmt.Errorf("rehearse: the recipe has no node %q", dispatch)
	}
	p := Plan{Dispatch: dispatch}
	for _, ref := range d.Next {
		n, ok := nodes[ref.Node]
		if !ok || ref.Anchor {
			continue
		}
		p.Candidates = append(p.Candidates, Candidate{Node: n.Name, Needs: needs(n.Recognition), Action: Describe(n.Action)})
	}
	if len(p.Candidates) == 0 {
		return Plan{}, fmt.Errorf("rehearse: node %q has no next list to choose from: name the recipe's dispatch node with --node", dispatch)
	}
	return p, nil
}

// Decide gives one frame to the dispatch: every candidate's recognition in
// one pass, in order, the first that hits taken as a run takes it. test
// should test the candidates after that hit without side effects a run
// would not have had (maabackend.Backend.TestDispatch).
func (p Plan) Decide(ctx context.Context, f Frame, img image.Image, test Tester) (Decision, error) {
	start := time.Now()
	d := Decision{T: f.T, Frame: f.Path}
	names := make([]string, len(p.Candidates))
	for i, c := range p.Candidates {
		names[i] = c.Node
	}
	rs, err := test(ctx, img, names)
	if err != nil {
		return d, fmt.Errorf("rehearse: %s: %w", f.Path, err)
	}
	if len(rs) != len(names) {
		return d, fmt.Errorf("rehearse: %s: %d results for %d states", f.Path, len(rs), len(names))
	}
	for i, c := range p.Candidates {
		if rs[i].Error != "" {
			if d.Errors == nil {
				d.Errors = map[string]string{}
			}
			d.Errors[c.Node] = rs[i].Error
		}
		switch {
		case rs[i].Hit && d.State == "":
			d.State, d.Action = c.Node, c.Action
		case rs[i].Hit:
			d.Also = append(d.Also, c.Node)
		case d.State == "":
			d.Missed = append(d.Missed, c.Node)
		}
	}
	d.MS = float64(time.Since(start).Microseconds()) / 1e3
	return d, nil
}

// needs lists what a recognition rests on, for the legend.
func needs(r recipe.Recognition) string {
	raw, err := json.Marshal(r)
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, k := range []string{"all_of", "any_of"} {
		if list, ok := m[k].([]any); ok {
			var names []string
			for _, x := range list {
				if s, ok := x.(string); ok {
					names = append(names, s)
				}
			}
			sep := " and "
			if k == "any_of" {
				sep = " or "
			}
			return strings.Join(names, sep)
		}
	}
	t, _ := m["type"].(string)
	return t
}

// Describe says what an action does, short enough to show beside a frame:
// its type and the fields that send input, key codes as key names.
func Describe(a recipe.Action) string {
	raw, err := json.Marshal(a)
	if err != nil {
		return a.Type
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return a.Type
	}
	if a.Type == "DoNothing" {
		return "does nothing"
	}
	out, _ := json.Marshal(brief(m))
	s := string(out)
	if len(s) > 600 {
		s = s[:600] + "…"
	}
	return s
}

// brief drops what does not say which input an action sends (boxes,
// colours, thresholds) and names the keys.
func brief(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := x[k]
			switch k {
			case "spec":
				// a fight's screen spec: only its skills' keys matter here
				if spec, ok := val.(map[string]any); ok {
					var ks []string
					if skills, ok := spec["skills"].([]any); ok {
						for _, s := range skills {
							if sm, ok := s.(map[string]any); ok {
								ks = append(ks, fmt.Sprint(sm["key"]))
							}
						}
					}
					out["skills"] = strings.Join(ks, ",")
				}
			case "readings", "hud", "controls", "localizer":
				// how it reads the screen, not what it sends
			case "key":
				out[k] = keyName(val)
			case "chord", "keys":
				if list, ok := val.([]any); ok {
					names := make([]string, len(list))
					for i, c := range list {
						names[i] = keyName(c)
					}
					out[k] = strings.Join(names, "+")
				}
			default:
				out[k] = brief(val)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = brief(x[i])
		}
		return out
	}
	return v
}

// keyName is a Windows virtual-key code as the name a player knows.
func keyName(v any) string {
	f, ok := v.(float64)
	if !ok {
		return fmt.Sprint(v)
	}
	c := int(f)
	names := map[int]string{1: "LMB", 2: "RMB", 4: "MMB", 8: "Backspace", 9: "Tab", 13: "Enter", 16: "Shift", 17: "Ctrl", 18: "Alt",
		19: "Pause", 27: "Esc", 32: "Space", 37: "Left", 38: "Up", 39: "Right", 40: "Down", 46: "Delete"}
	switch {
	case names[c] != "":
		return names[c]
	case c >= '0' && c <= '9', c >= 'A' && c <= 'Z':
		return string(rune(c))
	case c >= 112 && c <= 123:
		return fmt.Sprintf("F%d", c-111)
	}
	return fmt.Sprintf("VK%d", c)
}

// Legend is the dispatch as text for the judge: every state in the order
// the recipe tries them.
func (p Plan) Legend() string {
	var b strings.Builder
	for i, c := range p.Candidates {
		fmt.Fprintf(&b, "%d. %s", i+1, c.Node)
		if c.Needs != "" {
			fmt.Fprintf(&b, " — when: %s", c.Needs)
		}
		fmt.Fprintf(&b, " — does: %s\n", c.Action)
	}
	return b.String()
}

// ErrNoFrames says a rehearsal had nothing to look at.
var ErrNoFrames = errors.New("rehearse: no frames")
