package rehearse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // frames are JPEG or PNG
	"image/png"
	"os"
	"slices"
	"strings"

	"golang.org/x/image/draw"

	"github.com/portwatcher/aliceloop/pkg/transport"
)

// Model is the judge: the configured LLM endpoint or coding agent.
type Model interface {
	Turn(ctx context.Context, req transport.TurnRequest) (transport.TurnReply, error)
	Name() string
}

// Score is the judge's verdict on one decision.
type Score struct {
	T      float64 `json:"t"`
	Frame  string  `json:"frame"`
	State  string  `json:"state"`
	Action string  `json:"action,omitempty"`
	// Should is what a competent player does on this frame; Expected the
	// state of the dispatch that fits it ("" when none does, or the judge
	// could not say).
	Should   string `json:"should"`
	Expected string `json:"expected_state,omitempty"`
	// Score is 0 (harmful) to 10 (right); Reason says why.
	Score  int    `json:"score"`
	Reason string `json:"reason"`
	// Reused says the verdict comes from an earlier rehearsal that decided
	// the same on this frame.
	Reused bool `json:"reused,omitempty"`
}

// JudgeOptions configure the judging of a rehearsal.
type JudgeOptions struct {
	Model Model
	Plan  Plan
	// Game and Task say what the recipe is for; Notes is further context
	// the owner gives (a state table, the quest's steps).
	Game, Task, Notes string
	// Every is how often a decision that does not change is judged again,
	// in video seconds (default 10); Max caps the frames judged (default
	// 80). A change of state is always a frame to judge.
	Every float64
	Max   int
	// Batch is how many frames go to the model in one request (default 6);
	// Width the width they are shown at (default 1280).
	Batch, Width int
	// Baseline holds an earlier rehearsal's verdicts by Decision.Key: a
	// decision that did not change is not judged again.
	Baseline map[string]Score
	// Progress is told each batch's verdicts as they come.
	Progress func(done, total int)
}

func (o JudgeOptions) withDefaults() JudgeOptions {
	if o.Every <= 0 {
		o.Every = 10
	}
	if o.Max <= 0 {
		o.Max = 80
	}
	if o.Batch <= 0 {
		o.Batch = 6
	}
	if o.Width <= 0 {
		o.Width = 1280
	}
	return o
}

// Pick chooses the decisions to judge: the first frame of every stretch of
// one state, and one more every seconds of video inside a long stretch.
// Over limit, the picks are thinned evenly, the changes of state last.
func Pick(ds []Decision, every float64, limit int) []int {
	var picks []int
	change := map[int]bool{}
	last := -1.0
	for i, d := range ds {
		switch {
		case i == 0 || d.State != ds[i-1].State:
			picks, last = append(picks, i), d.T
			change[i] = true
		case d.T-last >= every:
			picks, last = append(picks, i), d.T
		}
	}
	if limit <= 0 || len(picks) <= limit {
		return picks
	}
	// keep the changes of state first, then fill up evenly with the rest
	var changes, rest []int
	for _, i := range picks {
		if change[i] {
			changes = append(changes, i)
		} else {
			rest = append(rest, i)
		}
	}
	keep := map[int]bool{}
	take := func(from []int, n int) {
		for k := 0; k < n && len(from) > 0; k++ {
			keep[from[k*len(from)/n]] = true
		}
	}
	if len(changes) >= limit {
		take(changes, limit)
	} else {
		take(changes, len(changes))
		take(rest, limit-len(changes))
	}
	var out []int
	for _, i := range picks {
		if keep[i] {
			out = append(out, i)
		}
	}
	return out
}

// Judge scores the picked decisions, a batch of frames a request, and
// returns the verdicts in the order of the decisions. A decision the
// baseline already judged is not sent.
func Judge(ctx context.Context, ds []Decision, o JudgeOptions) ([]Score, error) {
	o = o.withDefaults()
	if o.Model == nil {
		return nil, errors.New("rehearse: no model to judge with")
	}
	picks := Pick(ds, o.Every, o.Max)
	out := make([]Score, 0, len(picks))
	var todo []int
	for _, i := range picks {
		if s, ok := o.Baseline[ds[i].Key()]; ok {
			s.Reused, s.Frame = true, ds[i].Frame
			out = append(out, s)
			continue
		}
		todo = append(todo, i)
	}
	system := o.system()
	for at := 0; at < len(todo); at += o.Batch {
		batch := todo[at:min(len(todo), at+o.Batch)]
		scores, err := o.judgeBatch(ctx, system, ds, batch)
		if err != nil {
			return inOrder(out, ds, picks), err
		}
		out = append(out, scores...)
		if o.Progress != nil {
			o.Progress(min(len(todo), at+o.Batch), len(todo))
		}
	}
	return inOrder(out, ds, picks), nil
}

// inOrder sorts scores into the decisions' order. When judging stopped
// part way, the scores it has are kept, so a report still shows them and
// a later rehearsal can take them as its baseline.
func inOrder(scores []Score, ds []Decision, picks []int) []Score {
	order := map[string]int{}
	for n, i := range picks {
		order[ds[i].Frame] = n
	}
	sorted := slices.Clone(scores)
	slices.SortStableFunc(sorted, func(a, b Score) int { return order[a.Frame] - order[b.Frame] })
	return sorted
}

func (o JudgeOptions) system() string {
	var b strings.Builder
	b.WriteString("You review an automated game agent. The agent plays by a recipe: on every frame its dispatch tries a list of states in order, " +
		"takes the first whose recognition matches, and does that state's action. You are shown frames of a walkthrough video of the same game " +
		"and, for each, the state the agent's recipe took on that frame and what it would do. Judge whether that is the right thing to do " +
		"on that frame.\n\n")
	if o.Game != "" {
		fmt.Fprintf(&b, "Game: %s\n", o.Game)
	}
	if o.Task != "" {
		fmt.Fprintf(&b, "The agent's task: %s\n", o.Task)
	}
	b.WriteString("\nThe dispatch's states, in the order they are tried (names of recognitions say what must be on screen):\n")
	b.WriteString(o.Plan.Legend())
	if strings.TrimSpace(o.Notes) != "" {
		b.WriteString("\nNotes from the recipe's owner:\n" + strings.TrimSpace(o.Notes) + "\n")
	}
	b.WriteString(`
How to judge:
- Look only at what the frame shows. The video is another player's; their HUD may sit a little differently, and overlays of the
  video (a streamer's chat, subtitles) are not the game.
- Say first what a competent player would do on this frame (a few words), then which state of the list fits that ("" when none does).
- Score 0 to 10:
  9-10 the right state and action; 6-8 acceptable, harmless but not the best (a short wait where acting was possible);
  3-5 wrong but harmless (waiting through something that needs input, pressing a key that does nothing here);
  0-2 harmful (input into a dialogue, menu or death screen that it does not fit, attacking the wrong thing, missing a death,
  walking on while being hit, doing nothing in a fight).
- A loading screen, a cutscene or a movie needs no input: doing nothing there is right.
- "no state matched" means the agent waits and, if it lasts, stops as stuck.
- Do not guess what the next frames show. Keep the reason to one sentence that names what on the frame decides it.
Answer with the submit_scores function, one entry per frame, using the frame letters.`)
	return b.String()
}

// scoreTool is the function the judge answers with.
var scoreTool = transport.FunctionTool{
	Name:        "submit_scores",
	Description: "Submit one verdict per frame shown.",
	Parameters: json.RawMessage(`{"type":"object","properties":{"scores":{"type":"array","items":{"type":"object","properties":{` +
		`"frame":{"type":"string","description":"the frame's letter"},` +
		`"should":{"type":"string","description":"what a competent player does on this frame"},` +
		`"expected_state":{"type":"string","description":"the state of the list that fits, or an empty string"},` +
		`"score":{"type":"integer","minimum":0,"maximum":10},` +
		`"reason":{"type":"string"}},` +
		`"required":["frame","should","expected_state","score","reason"],"additionalProperties":false}}},` +
		`"required":["scores"],"additionalProperties":false}`),
}

type verdicts struct {
	Scores []struct {
		Frame    string `json:"frame"`
		Should   string `json:"should"`
		Expected string `json:"expected_state"`
		Score    int    `json:"score"`
		Reason   string `json:"reason"`
	} `json:"scores"`
}

func (o JudgeOptions) judgeBatch(ctx context.Context, system string, ds []Decision, batch []int) ([]Score, error) {
	var text strings.Builder
	var images []transport.TurnImage
	letter := func(n int) string { return string(rune('A' + n)) }
	for n, i := range batch {
		d := ds[i]
		state := d.State
		if state == "" {
			state = "no state matched"
		}
		fmt.Fprintf(&text, "Frame %s (video time %.1f s): the agent took %s", letter(n), d.T, state)
		if d.Action != "" {
			fmt.Fprintf(&text, " — does: %s", d.Action)
		}
		if i > 0 {
			prev := ds[i-1].State
			if prev == "" {
				prev = "no state matched"
			}
			fmt.Fprintf(&text, " (on the frame %.1f s before it took %s)", d.T-ds[i-1].T, prev)
		}
		text.WriteString("\n")
		url, err := frameURL(d.Frame, o.Width)
		if err != nil {
			return nil, err
		}
		images = append(images, transport.TurnImage{Label: "Frame " + letter(n), DataURL: url})
	}
	req := transport.TurnRequest{System: system, Tools: []transport.FunctionTool{scoreTool}, MaxOutputTokens: 4000,
		Messages: []transport.TurnMessage{{Role: "user", Text: text.String(), Images: images}}}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		reply, err := o.Model.Turn(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("rehearse: judging: %w", err)
		}
		scores, err := parseVerdicts(reply, ds, batch)
		if err == nil {
			return scores, nil
		}
		lastErr = err
		req.Messages = append(req.Messages, transport.TurnMessage{Role: "assistant", Text: reply.Text, Calls: reply.Calls})
		for _, c := range reply.Calls {
			req.Messages = append(req.Messages, transport.TurnMessage{Role: "tool", CallID: c.ID, Text: "rejected: " + err.Error()})
		}
		req.Messages = append(req.Messages, transport.TurnMessage{Role: "user",
			Text: "That answer was not usable: " + err.Error() + ". Call submit_scores once, with one entry for each frame letter."})
	}
	return nil, fmt.Errorf("rehearse: the judge's answer was not usable: %w", lastErr)
}

func parseVerdicts(reply transport.TurnReply, ds []Decision, batch []int) ([]Score, error) {
	var call *transport.ToolCall
	for i := range reply.Calls {
		if reply.Calls[i].Name == scoreTool.Name {
			call = &reply.Calls[i]
		}
	}
	if call == nil {
		return nil, errors.New("no submit_scores call")
	}
	var v verdicts
	if err := json.Unmarshal([]byte(call.Arguments), &v); err != nil {
		return nil, fmt.Errorf("submit_scores arguments: %w", err)
	}
	by := map[string]int{}
	for n := range v.Scores {
		by[strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(v.Scores[n].Frame, "Frame ")))] = n
	}
	out := make([]Score, 0, len(batch))
	for n, i := range batch {
		k, ok := by[string(rune('A'+n))]
		if !ok {
			return nil, fmt.Errorf("no verdict for frame %c", 'A'+n)
		}
		s := v.Scores[k]
		if s.Score < 0 || s.Score > 10 {
			return nil, fmt.Errorf("frame %c: score %d is not 0 to 10", 'A'+n, s.Score)
		}
		d := ds[i]
		out = append(out, Score{T: d.T, Frame: d.Frame, State: d.State, Action: d.Action, Should: strings.TrimSpace(s.Should),
			Expected: strings.TrimSpace(s.Expected), Score: s.Score, Reason: strings.TrimSpace(s.Reason)})
	}
	return out, nil
}

// frameURL is a frame as an inline PNG no wider than width.
func frameURL(path string, width int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	b := img.Bounds()
	if b.Dx() > width {
		h := b.Dy() * width / b.Dx()
		dst := image.NewRGBA(image.Rect(0, 0, width, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
