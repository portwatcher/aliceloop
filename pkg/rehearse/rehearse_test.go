package rehearse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

var keyF = 70

// loop is a small dispatch: a dialogue, a fight, a move and a wait.
func loop() recipe.Recipe {
	next := []recipe.Ref{{Node: "Talk"}, {Node: "Fight"}, {Node: "Go"}, {Node: "Wait"}}
	and := func(names ...string) recipe.Recognition {
		var r recipe.Recognition
		raw, _ := json.Marshal(map[string]any{"type": "And", "all_of": names})
		_ = json.Unmarshal(raw, &r)
		return r
	}
	return recipe.Recipe{Name: "quest", Entry: "Loop", Entries: []recipe.Entry{{Name: "Loop", Description: "advance the quest"}}, Nodes: []recipe.Node{
		{Name: "Loop", Recognition: recipe.Recognition{Type: "DirectHit"}, Action: recipe.Action{Type: "DoNothing"}, Next: next},
		{Name: "Talk", Recognition: and("Dlg.Icon"), Action: recipe.Action{Type: "AliceRequire", Require: &node.RequireParams{
			Macro: []node.MacroStep{{Key: &keyF}, {WaitMS: 180}}, Repeat: 50}}, Next: next},
		{Name: "Fight", Recognition: and("Hud", "Tgt.Enemy"), Action: recipe.Action{Type: "Key", Keys: []int{18, 49}}, Next: next},
		{Name: "Go", Recognition: and("Hud"), Action: recipe.Action{Type: "Key", Keys: []int{9}}, Next: next},
		{Name: "Wait", Recognition: and("Is.Unknown"), Action: recipe.Action{Type: "DoNothing"}, Next: next},
	}}
}

func TestPlanReadsTheDispatchAndNamesItsKeys(t *testing.T) {
	p, err := NewPlan(loop(), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Dispatch != "Loop" || len(p.Candidates) != 4 {
		t.Fatalf("%+v", p)
	}
	legend := p.Legend()
	for _, want := range []string{"1. Talk — when: Dlg.Icon", `"key":"F"`, "Hud and Tgt.Enemy", `"keys":"Alt+1"`, `"keys":"Tab"`, "4. Wait — when: Is.Unknown — does: does nothing"} {
		if !strings.Contains(legend, want) {
			t.Errorf("the legend lacks %q:\n%s", want, legend)
		}
	}
	if _, err := NewPlan(loop(), "Nowhere"); err == nil {
		t.Fatal("a dispatch node the recipe lacks")
	}
	r := loop()
	r.Nodes[0].Next = nil
	if _, err := NewPlan(r, ""); err == nil || !strings.Contains(err.Error(), "--node") {
		t.Fatalf("a node without a next list: %v", err)
	}
}

// hits is a tester that hits the named nodes.
func hits(names ...string) Tester {
	return func(_ context.Context, _ image.Image, asked []string) ([]Result, error) {
		out := make([]Result, len(asked))
		for i, n := range asked {
			out[i] = Result{Node: n}
			for _, h := range names {
				out[i].Hit = out[i].Hit || h == n
			}
		}
		return out, nil
	}
}

func TestDecideTakesTheFirstStateThatHits(t *testing.T) {
	p, _ := NewPlan(loop(), "")
	d, err := p.Decide(context.Background(), Frame{T: 4, Path: "f.png"}, nil, hits("Fight", "Go"))
	if err != nil || d.State != "Fight" || len(d.Missed) != 1 || d.Missed[0] != "Talk" || len(d.Also) != 1 || d.Also[0] != "Go" ||
		!strings.Contains(d.Action, "Alt+1") {
		t.Fatalf("%+v %v", d, err)
	}
	d, err = p.Decide(context.Background(), Frame{T: 6}, nil, hits())
	if err != nil || d.State != "" || len(d.Missed) != 4 {
		t.Fatalf("no state: %+v %v", d, err)
	}
	if a, b := (Decision{T: 4, State: "Go", Action: "x"}).Key(), (Decision{T: 4, State: "Go", Action: "y"}).Key(); a == b {
		t.Fatal("two actions, one key")
	}
}

func TestPickTakesEveryChangeAndLongStretchesAgain(t *testing.T) {
	var ds []Decision
	for i := 0; i < 40; i++ {
		state := "Go"
		if i >= 20 && i < 23 {
			state = "Talk"
		}
		ds = append(ds, Decision{T: float64(2 * i), State: state})
	}
	got := Pick(ds, 10, 0)
	// the start, every 10 s inside "Go", the change to Talk at 40 s, back at 46 s
	want := []int{0, 5, 10, 15, 20, 23, 28, 33, 38}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("picked %v, want %v", got, want)
	}
	// a cap keeps the changes of state
	capped := Pick(ds, 10, 4)
	has := map[int]bool{}
	for _, i := range capped {
		has[i] = true
	}
	if len(capped) != 4 || !has[0] || !has[20] || !has[23] {
		t.Fatalf("capped to %v", capped)
	}
}

// fakeJudge scores by the state it is told, and records its requests.
type fakeJudge struct {
	requests []transport.TurnRequest
	bad      int // answers to spoil first
	quota    int // requests answered before it fails (0: never fails)
}

func (f *fakeJudge) Name() string { return "fake" }

func (f *fakeJudge) Turn(_ context.Context, req transport.TurnRequest) (transport.TurnReply, error) {
	f.requests = append(f.requests, req)
	if f.quota > 0 && len(f.requests) > f.quota {
		return transport.TurnReply{}, errors.New("you've hit your limit")
	}
	if f.bad > 0 {
		f.bad--
		return transport.TurnReply{Text: "I think it is fine."}, nil
	}
	type entry struct {
		Frame    string `json:"frame"`
		Should   string `json:"should"`
		Expected string `json:"expected_state"`
		Score    int    `json:"score"`
		Reason   string `json:"reason"`
	}
	var out struct {
		Scores []entry `json:"scores"`
	}
	for n, line := range strings.Split(strings.TrimSpace(req.Messages[0].Text), "\n") {
		e := entry{Frame: string(rune('A' + n)), Should: "go on", Score: 9, Reason: "fits"}
		if strings.Contains(line, "the agent took Go") {
			e.Should, e.Expected, e.Score, e.Reason = "advance the dialogue", "Talk", 2, "a dialogue is open"
		}
		out.Scores = append(out.Scores, e)
	}
	raw, _ := json.Marshal(out)
	return transport.TurnReply{Calls: []transport.ToolCall{{ID: "1", Name: "submit_scores", Arguments: string(raw)}}}, nil
}

func frameFile(t *testing.T, dir string, n int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	img.Set(n, 0, color.RGBA{255, 0, 0, 255})
	path := filepath.Join(dir, fmt.Sprintf("%03d.png", n))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestJudgeScoresBatchesAndReusesTheBaseline(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewPlan(loop(), "")
	var ds []Decision
	for i, state := range []string{"Talk", "Go", "Go", "Wait", "Fight"} {
		ds = append(ds, Decision{T: float64(2 * i), Frame: frameFile(t, dir, i), State: state, Action: "a"})
	}
	j := &fakeJudge{bad: 1}
	o := JudgeOptions{Model: j, Plan: p, Game: "A game", Task: "advance the quest", Notes: "talk first", Batch: 3, Width: 800}
	scores, err := Judge(context.Background(), ds, o)
	if err != nil {
		t.Fatal(err)
	}
	// four changes of state: Talk, Go, Wait, Fight
	if len(scores) != 4 || scores[0].State != "Talk" || scores[1].State != "Go" || scores[1].Score != 2 || scores[1].Expected != "Talk" || scores[3].State != "Fight" {
		t.Fatalf("%+v", scores)
	}
	// two batches (3 + 1) and one retry of the spoiled answer
	if len(j.requests) != 3 {
		t.Fatalf("%d requests", len(j.requests))
	}
	first := j.requests[0]
	if len(first.Messages[0].Images) != 3 || !strings.HasPrefix(first.Messages[0].Images[0].DataURL, "data:image/png;base64,") ||
		!strings.Contains(first.System, "1. Talk") || !strings.Contains(first.System, "talk first") || len(first.Tools) != 1 {
		t.Fatalf("the request: %d images, system %q", len(first.Messages[0].Images), first.System[:80])
	}
	// the frames are shown no wider than asked
	raw := first.Messages[0].Images[0].DataURL
	if len(raw) > 200000 {
		t.Fatalf("an 800-wide blank frame took %d bytes", len(raw))
	}

	// a later rehearsal: Go became Talk on the second frame; only that decision is judged again
	base := map[string]Score{}
	for _, s := range scores {
		base[Decision{T: s.T, State: s.State, Action: s.Action}.Key()] = s
	}
	ds[1].State, ds[2].State = "Talk", "Talk"
	j2 := &fakeJudge{}
	o.Model, o.Baseline = j2, base
	again, err := Judge(context.Background(), ds, o)
	if err != nil {
		t.Fatal(err)
	}
	// Talk now runs from 0 to 4 s: one stretch, so three picks, all known but none new... the Talk at 0 s is reused
	reused := 0
	for _, s := range again {
		if s.Reused {
			reused++
		}
	}
	if len(again) != 3 || reused != 3 || len(j2.requests) != 0 {
		t.Fatalf("%d verdicts, %d reused, %d requests: %+v", len(again), reused, len(j2.requests), again)
	}
}

// A judge that stops part way (a quota) keeps the scores it has, in order,
// and the report says judging stopped.
func TestJudgeStoppedPartWayKeepsItsScores(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewPlan(loop(), "")
	var ds []Decision
	for i, state := range []string{"Talk", "Go", "Wait", "Fight"} {
		ds = append(ds, Decision{T: float64(2 * i), Frame: frameFile(t, dir, i), State: state, Action: "a"})
	}
	o := JudgeOptions{Model: &fakeJudge{quota: 1}, Plan: p, Batch: 2, Width: 800}
	scores, err := Judge(context.Background(), ds, o)
	if err == nil || len(scores) != 2 || scores[0].State != "Talk" || scores[1].State != "Go" {
		t.Fatalf("err %v, scores %+v", err, scores)
	}
	sum := Summarize(ds, scores, 6)
	sum.JudgeError = err.Error()
	if md := sum.Markdown("t"); !strings.Contains(md, "Judging stopped part way") || !strings.Contains(md, "hit your limit") {
		t.Fatal(md)
	}
}

func TestSummaryGroupsTheFindings(t *testing.T) {
	ds := []Decision{{T: 0, State: "Talk", MS: 700}, {T: 2, State: "Go", MS: 900}, {T: 4, State: "Go", MS: 800}, {T: 6, State: "", MS: 800}, {T: 8, State: "Go", MS: 800}}
	scores := []Score{
		{T: 0, Frame: "0.png", State: "Talk", Score: 10, Should: "talk"},
		{T: 2, Frame: "1.png", State: "Go", Score: 2, Expected: "Talk", Should: "advance the dialogue", Reason: "a dialogue is open"},
		{T: 6, Frame: "3.png", State: "", Score: 4, Expected: "", Should: "close the menu", Reason: "a menu covers the screen"},
		{T: 8, Frame: "4.png", State: "Go", Score: 5, Expected: "Talk", Should: "advance the dialogue", Reason: "a dialogue is open", Reused: true},
	}
	s := Summarize(ds, scores, 6)
	if s.Pass || s.Low != 3 || s.Judged != 4 || s.Reused != 1 || s.Unmatched != 1 || s.MSPerFrame != 800 || len(s.Stretches) != 4 {
		t.Fatalf("%+v", s)
	}
	if len(s.Findings) != 2 || s.Findings[0].Took != "Go" || s.Findings[0].Expected != "Talk" || s.Findings[0].Worst != 2 || len(s.Findings[0].Frames) != 2 ||
		s.Findings[0].Frames[0].Score != 2 || s.Findings[1].Took != "" {
		t.Fatalf("findings %+v", s.Findings)
	}
	old := []Decision{{T: 0, State: "Talk"}, {T: 2, State: "Wait"}, {T: 4, State: "Go"}}
	s.Compare(Summary{Mean: 3, Low: 5}, ds, old)
	md := s.Markdown("quest on clip.mkv")
	for _, want := range []string{"NEEDS WORK", "Took Go, expected Talk: 2 frames, worst 2", "**2/10** at 2.0 s (`1.png`): should advance the dialogue",
		"Took (no state matched), expected another action", "mean 3.0 → 5.2", "decides otherwise on 1 frames", "| Go | 3 | 2 | 3.5 | 2 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("the report lacks %q:\n%s", want, md)
		}
	}
	if ok := Summarize(ds, scores[:1], 6); !ok.Pass {
		t.Fatal("one frame scored 10 does not pass")
	}
	if none := Summarize(ds, nil, 6); none.Pass || !strings.Contains(none.Markdown("x"), "NOT JUDGED") {
		t.Fatal("a rehearsal without a judge passes nothing")
	}
}
