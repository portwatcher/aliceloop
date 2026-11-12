package rehearse

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Labeled is one frame of a regression set (docs/state-design.md §10.3):
// the frame's file, its time, the decisions a player would accept on it
// and the state fields' accepted values. A field or a decision left out is
// not scored on that frame.
type Labeled struct {
	Frame     string              `json:"frame"`
	T         float64             `json:"t"`
	Decisions []string            `json:"decisions,omitempty"`
	Facts     map[string][]string `json:"facts,omitempty"`
}

// ReadSet reads a regression set, one Labeled per line.
func ReadSet(path string) ([]Labeled, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Labeled
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var l Labeled
		d := json.NewDecoder(strings.NewReader(line))
		d.DisallowUnknownFields()
		if err := d.Decode(&l); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, l)
	}
	return out, sc.Err()
}

// Tally is one field's or the decisions' score on a set.
type Tally struct {
	Name  string  `json:"name"`
	Right int     `json:"right"`
	Of    int     `json:"of"`
	Rate  float64 `json:"rate"`
}

// Miss is one frame scored wrong, attributed to the first layer that is
// wrong on it (docs/state-design.md §10.5): "state" when a field the
// decision depends on disagrees with its label (Fields says which, with
// the raw reading the field took it from), "decision" when every such
// field agrees and the decision is still not one of the labelled ones,
// "fact" when the decision is right but a labelled field is wrong.
type Miss struct {
	Frame  string            `json:"frame"`
	T      float64           `json:"t"`
	Layer  string            `json:"layer"`
	Want   []string          `json:"want,omitempty"`
	Got    string            `json:"got,omitempty"`
	Fields map[string]string `json:"fields,omitempty"` // field -> "got X, labelled Y (reading R: raw)"
}

// Regression is a set's result.
type Regression struct {
	Frames    int     `json:"frames"`
	Decisions Tally   `json:"decisions"`
	Fields    []Tally `json:"fields"`
	Misses    []Miss  `json:"misses"`
	// Broken are the frames whose decision was right in the baseline and
	// is wrong now; Fixed the converse.
	Broken []string `json:"broken,omitempty"`
	Fixed  []string `json:"fixed,omitempty"`
}

// Compare scores decisions against a regression set. r is the recipe the
// decisions came from: the fields each candidate's AliceState condition
// names are what a wrong decision is traced to. before, when not nil, is
// an earlier run's regression on the same set.
func Compare(set []Labeled, decisions []Decision, r recipe.Recipe, before *Regression) (Regression, error) {
	if len(set) != len(decisions) {
		return Regression{}, fmt.Errorf("regress: %d labelled frames, %d decisions", len(set), len(decisions))
	}
	needs := conditionFields(r)
	out := Regression{Frames: len(set), Decisions: Tally{Name: "decisions"}}
	fieldScores := map[string]*Tally{}
	var from map[string]string
	if r.State != nil {
		from = map[string]string{}
		for _, f := range r.State.Fields {
			from[f.Name] = f.From
		}
	}
	for i, l := range set {
		d := decisions[i]
		wrongFacts := map[string]string{}
		for _, name := range slices.Sorted(maps.Keys(l.Facts)) {
			want := l.Facts[name]
			s := fieldScores[name]
			if s == nil {
				s = &Tally{Name: name}
				fieldScores[name] = s
			}
			s.Of++
			got, known := d.Facts[name]
			if known && slices.Contains(want, got) {
				s.Right++
				continue
			}
			if !known {
				got = "unknown"
			}
			msg := fmt.Sprintf("got %s, labelled %s", got, strings.Join(want, " or "))
			if rd := from[name]; rd != "" {
				if raw, ok := d.Readings[rd]; ok {
					msg += fmt.Sprintf(" (reading %s: %q)", rd, raw.Text)
				}
			}
			wrongFacts[name] = msg
		}
		m := Miss{Frame: l.Frame, T: l.T, Want: l.Decisions, Got: d.State}
		decisionWrong := false
		if len(l.Decisions) > 0 {
			out.Decisions.Of++
			if slices.Contains(l.Decisions, d.State) {
				out.Decisions.Right++
			} else {
				decisionWrong = true
			}
		}
		switch {
		case decisionWrong:
			m.Layer = "decision"
			involved := map[string]bool{}
			for _, n := range append(slices.Clone(l.Decisions), d.State) {
				for _, f := range needs[n] {
					involved[f] = true
				}
			}
			for name, msg := range wrongFacts {
				if involved[name] {
					if m.Fields == nil {
						m.Fields = map[string]string{}
					}
					m.Fields[name] = msg
				}
			}
			if len(m.Fields) > 0 {
				m.Layer = "state"
			}
		case len(wrongFacts) > 0:
			m.Layer, m.Fields = "fact", wrongFacts
		default:
			continue
		}
		out.Misses = append(out.Misses, m)
	}
	out.Decisions.Rate = rate(out.Decisions)
	for _, name := range slices.Sorted(maps.Keys(fieldScores)) {
		s := *fieldScores[name]
		s.Rate = rate(s)
		out.Fields = append(out.Fields, s)
	}
	if before != nil {
		was := map[string]bool{}
		for _, m := range before.Misses {
			if m.Layer != "fact" {
				was[m.Frame] = true
			}
		}
		now := map[string]bool{}
		for _, m := range out.Misses {
			if m.Layer != "fact" {
				now[m.Frame] = true
			}
		}
		for _, l := range set {
			if len(l.Decisions) == 0 {
				continue
			}
			switch {
			case now[l.Frame] && !was[l.Frame]:
				out.Broken = append(out.Broken, l.Frame)
			case was[l.Frame] && !now[l.Frame]:
				out.Fixed = append(out.Fixed, l.Frame)
			}
		}
	}
	return out, nil
}

func rate(s Tally) float64 {
	if s.Of == 0 {
		return 1
	}
	return float64(s.Right) / float64(s.Of)
}

// conditionFields maps each node whose recognition is an AliceState to
// the fields its condition names.
func conditionFields(r recipe.Recipe) map[string][]string {
	out := map[string][]string{}
	for _, n := range r.Nodes {
		if n.Recognition.State != nil {
			out[n.Name] = n.Recognition.State.When.Fields()
		}
	}
	return out
}

// Pass says whether the regression meets min on the decisions and on
// every field, and broke nothing the baseline had right.
func (g Regression) Pass(min float64) bool {
	if g.Decisions.Of > 0 && g.Decisions.Rate < min || len(g.Broken) > 0 {
		return false
	}
	for _, s := range g.Fields {
		if s.Rate < min {
			return false
		}
	}
	return true
}

// WriteMarkdown writes the regression for a person.
func (g Regression) WriteMarkdown(w io.Writer, title string, min float64) error {
	var b strings.Builder
	verdict := "passes"
	if !g.Pass(min) {
		verdict = "**fails**"
	}
	fmt.Fprintf(&b, "# Regression: %s\n\n%d frames; %s the gate of %.0f%%.\n\n| Scored | Right | Rate |\n| --- | --- | --- |\n", title, g.Frames, verdict, min*100)
	for _, s := range append([]Tally{g.Decisions}, g.Fields...) {
		fmt.Fprintf(&b, "| %s | %d of %d | %.1f%% |\n", s.Name, s.Right, s.Of, s.Rate*100)
	}
	if len(g.Broken)+len(g.Fixed) > 0 {
		fmt.Fprintf(&b, "\nAgainst the baseline: broken %v, fixed %v.\n", g.Broken, g.Fixed)
	}
	if len(g.Misses) > 0 {
		b.WriteString("\n## Misses, by the first layer wrong\n\n| Frame | t | Layer | Wanted | Got | Fields |\n| --- | --- | --- | --- | --- | --- |\n")
		for _, m := range g.Misses {
			var fs []string
			for _, k := range slices.Sorted(maps.Keys(m.Fields)) {
				fs = append(fs, fmt.Sprintf("`%s` %s", k, strings.ReplaceAll(m.Fields[k], "|", "\\|")))
			}
			fmt.Fprintf(&b, "| %s | %.1f | %s | %s | %s | %s |\n", m.Frame, m.T, m.Layer, strings.Join(m.Want, ", "), m.Got, strings.Join(fs, "; "))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
