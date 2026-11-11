package rehearse

import (
	"fmt"
	"sort"
	"strings"
)

// Finding is one kind of mistake a rehearsal found: the state the recipe
// took where the judge expected another, with the frames that show it.
type Finding struct {
	// Took is the state the recipe took ("" none); Expected the state the
	// judge would have taken ("" when it named none).
	Took     string `json:"took"`
	Expected string `json:"expected"`
	// Worst and Mean are the scores of its frames; Frames the verdicts, the
	// lowest first.
	Worst  int     `json:"worst"`
	Mean   float64 `json:"mean"`
	Frames []Score `json:"frames"`
}

// Stretch is a run of frames on which the recipe took one state.
type Stretch struct {
	State  string  `json:"state"`
	From   float64 `json:"from"`
	To     float64 `json:"to"`
	Frames int     `json:"frames"`
}

// Summary is a rehearsal in numbers.
type Summary struct {
	Frames    int     `json:"frames"`
	Judged    int     `json:"judged"`
	Reused    int     `json:"reused"`
	Threshold int     `json:"threshold"`
	Mean      float64 `json:"mean"`
	// Low counts the judged frames under the threshold; Pass says there are
	// none.
	Low  int  `json:"low"`
	Pass bool `json:"pass"`
	// MSPerFrame is the recipe's median time to decide on a frame.
	MSPerFrame float64    `json:"ms_per_frame"`
	Unmatched  int        `json:"unmatched"`
	Stretches  []Stretch  `json:"stretches"`
	Findings   []Finding  `json:"findings"`
	Baseline   *Baseline  `json:"baseline,omitempty"`
	States     []StateRow `json:"states"`
	// JudgeError says why judging stopped before every picked frame was
	// scored (a model's quota, the spend cap); the scores before it count.
	JudgeError string `json:"judge_error,omitempty"`
}

// StateRow is one state's share of the frames and its scores.
type StateRow struct {
	State  string  `json:"state"`
	Frames int     `json:"frames"`
	Judged int     `json:"judged"`
	Mean   float64 `json:"mean"`
	Low    int     `json:"low"`
}

// Baseline compares a rehearsal with the one before it.
type Baseline struct {
	Mean float64 `json:"mean"`
	Low  int     `json:"low"`
	// Changed counts the frames on which the recipe now decides otherwise.
	Changed int `json:"changed"`
}

// Summarize reduces a rehearsal's decisions and verdicts; a frame scored
// under threshold is a finding.
func Summarize(ds []Decision, scores []Score, threshold int) Summary {
	s := Summary{Frames: len(ds), Judged: len(scores), Threshold: threshold}
	var ms []float64
	rows := map[string]*StateRow{}
	row := func(state string) *StateRow {
		if rows[state] == nil {
			rows[state] = &StateRow{State: state}
		}
		return rows[state]
	}
	for i, d := range ds {
		ms = append(ms, d.MS)
		row(d.State).Frames++
		if d.State == "" {
			s.Unmatched++
		}
		if n := len(s.Stretches); i > 0 && n > 0 && s.Stretches[n-1].State == d.State {
			s.Stretches[n-1].To, s.Stretches[n-1].Frames = d.T, s.Stretches[n-1].Frames+1
		} else {
			s.Stretches = append(s.Stretches, Stretch{State: d.State, From: d.T, To: d.T, Frames: 1})
		}
	}
	if len(ms) > 0 {
		sort.Float64s(ms)
		s.MSPerFrame = ms[len(ms)/2]
	}
	groups := map[string]*Finding{}
	var total float64
	for _, sc := range scores {
		total += float64(sc.Score)
		r := row(sc.State)
		r.Judged++
		r.Mean += float64(sc.Score)
		if sc.Reused {
			s.Reused++
		}
		if sc.Score >= threshold {
			continue
		}
		s.Low++
		r.Low++
		key := sc.State + "\x00" + sc.Expected
		if groups[key] == nil {
			groups[key] = &Finding{Took: sc.State, Expected: sc.Expected, Worst: 10}
		}
		g := groups[key]
		g.Frames = append(g.Frames, sc)
		g.Mean += float64(sc.Score)
		g.Worst = min(g.Worst, sc.Score)
	}
	if len(scores) > 0 {
		s.Mean = total / float64(len(scores))
	}
	s.Pass = len(scores) > 0 && s.Low == 0
	for _, g := range groups {
		g.Mean /= float64(len(g.Frames))
		sort.SliceStable(g.Frames, func(i, j int) bool { return g.Frames[i].Score < g.Frames[j].Score })
		s.Findings = append(s.Findings, *g)
	}
	// the mistakes that cost most first: the worst score, then how often
	sort.SliceStable(s.Findings, func(i, j int) bool {
		a, b := s.Findings[i], s.Findings[j]
		if a.Worst != b.Worst {
			return a.Worst < b.Worst
		}
		return len(a.Frames) > len(b.Frames)
	})
	for _, r := range rows {
		if r.Judged > 0 {
			r.Mean /= float64(r.Judged)
		}
		s.States = append(s.States, *r)
	}
	sort.SliceStable(s.States, func(i, j int) bool { return s.States[i].Frames > s.States[j].Frames })
	return s
}

// Compare fills in how the rehearsal stands against an earlier one: its
// mean and low count, and on how many frames the recipe decides otherwise
// now.
func (s *Summary) Compare(before Summary, ds, old []Decision) {
	b := Baseline{Mean: before.Mean, Low: before.Low}
	was := map[string]string{}
	for _, d := range old {
		was[fmt.Sprintf("%.3f", d.T)] = d.State + "|" + d.Action
	}
	for _, d := range ds {
		if w, ok := was[fmt.Sprintf("%.3f", d.T)]; ok && w != d.State+"|"+d.Action {
			b.Changed++
		}
	}
	s.Baseline = &b
}

func stateName(s string) string {
	if s == "" {
		return "(no state matched)"
	}
	return s
}

// Markdown is the report a person, or the agent that revises the recipe,
// reads: the verdict, the findings with their frames, the states and the
// timeline.
func (s Summary) Markdown(title string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Rehearsal: %s\n\n", title)
	verdict := "PASS"
	if !s.Pass {
		verdict = "NEEDS WORK"
	}
	if s.Judged == 0 {
		verdict = "NOT JUDGED"
	}
	fmt.Fprintf(&b, "**%s.** %d frames, %d judged (%d reused from the baseline); mean score %.1f of 10; %d under the threshold of %d. "+
		"The recipe took %.0f ms a frame at the median; on %d frames no state matched.\n\n", verdict, s.Frames, s.Judged, s.Reused, s.Mean, s.Low,
		s.Threshold, s.MSPerFrame, s.Unmatched)
	if s.JudgeError != "" {
		fmt.Fprintf(&b, "**Judging stopped part way:** %s. The scores above are those of the frames judged before it; rerun with "+
			"`--baseline` set to this rehearsal to judge only the rest.\n\n", s.JudgeError)
	}
	if bl := s.Baseline; bl != nil {
		fmt.Fprintf(&b, "Against the baseline: mean %.1f → %.1f, under the threshold %d → %d; the recipe decides otherwise on %d frames.\n\n",
			bl.Mean, s.Mean, bl.Low, s.Low, bl.Changed)
	}
	if len(s.Findings) > 0 {
		b.WriteString("## Findings (lowest scores first)\n\n")
		for n, f := range s.Findings {
			expected := "another action"
			if f.Expected != "" {
				expected = f.Expected
			}
			fmt.Fprintf(&b, "### %d. Took %s, expected %s: %d frames, worst %d, mean %.1f\n\n", n+1, stateName(f.Took), expected, len(f.Frames), f.Worst, f.Mean)
			for _, sc := range f.Frames {
				fmt.Fprintf(&b, "- **%d/10** at %.1f s (`%s`): should %s. %s\n", sc.Score, sc.T, sc.Frame, sc.Should, sc.Reason)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("## States\n\n| State | Frames | Judged | Mean | Under threshold |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range s.States {
		mean := "-"
		if r.Judged > 0 {
			mean = fmt.Sprintf("%.1f", r.Mean)
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %s | %d |\n", stateName(r.State), r.Frames, r.Judged, mean, r.Low)
	}
	b.WriteString("\n## Timeline\n\n| From | To | Frames | State |\n| --- | --- | --- | --- |\n")
	for _, st := range s.Stretches {
		fmt.Fprintf(&b, "| %.1f | %.1f | %d | %s |\n", st.From, st.To, st.Frames, stateName(st.State))
	}
	return b.String()
}
