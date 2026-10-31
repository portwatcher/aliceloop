package cooktui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func press(m *Model, code rune, mod tea.KeyMod) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code, Mod: mod})
	return cmd
}

func attachCfg(t *testing.T) Config {
	return Config{Dir: t.TempDir(), Name: "zzz_liyue", State: harness.DirNew, BudgetUSD: 5,
		Attach: func(p string) (harness.Attachment, error) { return harness.Attach(p, recipe.Library{}) }}
}

// TestPromptTakesTextAndAttachments drives the prompt box: Shift+Enter and
// a trailing backslash insert new lines, a paste of paths attaches files
// typed by what they are, a dragged path typed as keys is attached on
// Enter, Backspace on the empty box removes the last one, and the steps
// that follow skip the executable pick once a .exe is attached.
func TestPromptTakesTextAndAttachments(t *testing.T) {
	tmp := t.TempDir()
	notes, exe := filepath.Join(tmp, "team.md"), filepath.Join(tmp, "Game.exe")
	os.WriteFile(notes, []byte("Ellen, Lycaon, Soukaku"), 0o600)
	os.WriteFile(exe, []byte("MZ"), 0o600)
	base, _ := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	m := New(context.Background(), attachCfg(t))

	typeText(m, "Everything the same")
	press(m, tea.KeyEnter, tea.ModShift)
	typeText(m, `change the route\`)
	press(m, tea.KeyEnter, 0)
	typeText(m, "to Liyue")
	if got := m.prompt.Value(); got != "Everything the same\nchange the route\nto Liyue" {
		t.Fatalf("prompt %q", got)
	}
	m.Update(tea.PasteMsg{Content: fmt.Sprintf("%q %q", base, notes)})
	if len(m.plan.Attachments) != 2 || m.plan.Attachments[0].Kind != harness.AttachRecipe || m.plan.Attachments[1].Kind != harness.AttachText {
		t.Fatalf("attachments %+v (%s)", m.plan.Attachments, m.err)
	}
	if !strings.Contains(m.View().Content, "derived from zzz_daily") || !strings.Contains(m.View().Content, "team.md") {
		t.Fatalf("view %s", m.View().Content)
	}
	m.Update(tea.PasteMsg{Content: " and/or "})
	if !strings.HasSuffix(m.prompt.Value(), " and/or ") || len(m.plan.Attachments) != 2 {
		t.Fatalf("prose pasted as a path: %q", m.prompt.Value())
	}
	m.prompt.SetValue(m.prompt.Value() + `"` + exe + `"`)
	press(m, tea.KeyEnter, 0)
	if m.step != stepPrompt || len(m.plan.Attachments) != 3 || strings.Contains(m.prompt.Value(), exe) {
		t.Fatalf("typed path: step %d, %+v, %q", m.step, m.plan.Attachments, m.prompt.Value())
	}
	press(m, tea.KeyEnter, 0)
	if m.step != stepBudget || m.plan.Task != "Everything the same\nchange the route\nto Liyue and/or" {
		t.Fatalf("after Enter: step %d, task %q (%s)", m.step, m.plan.Task, m.err)
	}
	press(m, tea.KeyEscape, 0)
	if m.step != stepPrompt {
		t.Fatalf("Esc went to %d", m.step)
	}
	m.prompt.SetValue("")
	press(m, tea.KeyBackspace, 0)
	if len(m.plan.Attachments) != 2 {
		t.Fatalf("Backspace kept %d attachments", len(m.plan.Attachments))
	}
	press(m, tea.KeyEnter, 0)
	if m.step != stepGame || m.plan.Task != "" {
		t.Fatalf("an attached task text alone: step %d (%s)", m.step, m.err)
	}
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if m.step != stepBudget || m.plan.Game != "" {
		t.Fatalf("Later: step %d game %q", m.step, m.plan.Game)
	}
	m.input.SetValue("zero")
	press(m, tea.KeyEnter, 0)
	if m.err == "" || m.step != stepBudget {
		t.Fatal("a bad budget was accepted")
	}
}

func TestQuestionsAreAnsweredInline(t *testing.T) {
	m := New(context.Background(), attachCfg(t))
	m.step = stepRunning
	reply := make(chan []clarify.Answer, 1)
	req := clarify.Request{Round: 3, Reason: "the team", Questions: []clarify.Question{
		{ID: "team", Question: "Which team?", Options: []clarify.Option{{Label: "Ellen"}, {Label: "Miyabi"}}},
		{ID: "skills", Question: "Which skills?", MultiSelect: true, Options: []clarify.Option{{Label: "EX"}, {Label: "Ult"}, {Label: "Chain"}}},
		{ID: "note", Question: "Anything else?"},
		{ID: "exe", Question: "Where is the game?", Kind: clarify.KindPath},
	}}
	m.Update(questionMsg{req: req, reply: reply})
	if !strings.Contains(m.View().Content, "Which team?") {
		t.Fatalf("view %s", m.View().Content)
	}
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyDown, 0)
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	press(m, tea.KeyEnter, 0)
	typeText(m, "rotation EQ")
	press(m, tea.KeyEnter, 0)
	typeText(m, filepath.Join(t.TempDir(), "missing.exe"))
	press(m, tea.KeyEnter, 0)
	if m.err == "" {
		t.Fatal("a missing executable was accepted")
	}
	m.input.SetValue("")
	press(m, tea.KeyEnter, 0)
	got := <-reply
	want := []string{"Miyabi", "EX,Chain", "rotation EQ", "skipped"}
	for i, a := range got {
		v := a.Text
		if len(a.Selected) > 0 {
			v = strings.Join(a.Selected, ",")
		}
		if a.Skipped {
			v = "skipped"
		}
		if v != want[i] {
			t.Fatalf("answer %d %+v, want %s", i, a, want[i])
		}
	}
	if m.ask != nil {
		t.Fatal("the question stayed open")
	}
}

// syncBuffer is the program's output.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, out *syncBuffer, text string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), text) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in the output:\n%s", text, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestFlowRunsACookHeadless runs the whole flow as a program on piped
// input: the prompt, the executable and budget picks, a cook that prints,
// reports its meter and asks a question answered with a key, and the end.
func TestFlowRunsACookHeadless(t *testing.T) {
	var got Plan
	cfg := attachCfg(t)
	cfg.Run = func(ctx context.Context, p Plan, h Hooks) (Result, error) {
		got = p
		fmt.Fprintln(h.Out, "r01 #0001 screenshot {} → main 1280x720")
		h.Observe(harness.Event{Kind: harness.EventCall, Counters: harness.Counters{ToolCalls: 1, SpentUSD: 0.12}, Caps: harness.CapsView{BudgetUSD: p.BudgetUSD, MaxToolCalls: 200}})
		a, err := h.Clarifier.Ask(ctx, clarify.Request{Round: 1, Questions: []clarify.Question{{ID: "lang", Question: "Which language?", Options: []clarify.Option{{Label: "zh-CN"}, {Label: "en-US"}}}}})
		if err != nil {
			return Result{}, err
		}
		return Result{Status: harness.StatusVerified, Reason: a[0].Selected[0], RecipeDir: cfg.Dir, Session: "s1"}, nil
	}
	in, w := io.Pipe()
	out := &syncBuffer{}
	type ended struct {
		r   Result
		err error
	}
	done := make(chan ended, 1)
	go func() {
		r, err := Run(context.Background(), cfg, in, out, tea.WithWindowSize(100, 30))
		done <- ended{r, err}
	}()
	waitFor(t, out, "What should the recipe do?")
	io.WriteString(w, "Claim the daily rewards\r")
	waitFor(t, out, "executable")
	io.WriteString(w, "2")
	waitFor(t, out, "Budget in US dollars")
	io.WriteString(w, "\x7f\x7f\x7f\x7f3.5\r")
	waitFor(t, out, "Which language?")
	io.WriteString(w, "2")
	select {
	case e := <-done:
		if e.err != nil || e.r.Status != harness.StatusVerified || e.r.Reason != "en-US" {
			t.Fatalf("result %+v: %v\n%s", e.r, e.err, out.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the flow did not end:\n%s", out.String())
	}
	w.Close()
	if got.Task != "Claim the daily rewards" || got.BudgetUSD != 3.5 || got.Game != "" {
		t.Fatalf("plan %+v", got)
	}
	for _, want := range []string{"r01 #0001 screenshot", "✔ verified", "$3.50"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in the output:\n%s", want, out.String())
		}
	}
}

// With a coding agent's subscription the budget step does not say the
// requests are billed: the ledger meters none of them.
func TestBudgetWarningForAnUnmeteredAgent(t *testing.T) {
	cfg := attachCfg(t)
	cfg.Model, cfg.Unmetered = "codex/gpt-6 through its CLI", true
	m := New(context.Background(), cfg)
	m.enter(stepBudget)
	v := m.View().Content
	if !strings.Contains(v, "the ledger meters none of its") || strings.Contains(v, "Cooking spends money") {
		t.Fatalf("view %s", v)
	}
}

// A run's evidence pasted onto the prompt is a run attachment: the header
// says the cook revises from it and the prompt asks what to fix, naming
// where it failed.
func TestPromptWithARunAttached(t *testing.T) {
	id := "20261031T101500Z-3f9a1c2e"
	dir := filepath.Join(t.TempDir(), "zzz_daily", id)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "run.json"), []byte(`{"recipe":"zzz_daily","passed":false,"error":"Lottery failed",
		"entries":[{"index":1,"name":"Lottery","pass":1,"outcome":"failed","report":{"failed_node":"Lottery.Claim","failed_text":"no target box"}}]}`), 0o600)
	m := New(context.Background(), attachCfg(t))
	m.Update(tea.PasteMsg{Content: fmt.Sprintf("%q", dir)})
	if len(m.plan.Attachments) != 1 || m.plan.Attachments[0].Kind != harness.AttachRun {
		t.Fatalf("attachments %+v (%s)", m.plan.Attachments, m.err)
	}
	view := m.View().Content
	for _, want := range []string{"revises from run " + id, "What should the cook fix? Run " + id + " failed at entry Lottery, node Lottery.Claim: no target box", "run evidence"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view lacks %q:\n%s", want, view)
		}
	}
	base, _ := filepath.Abs(filepath.Join("..", "..", "examples", "zzz_daily"))
	m.Update(tea.PasteMsg{Content: fmt.Sprintf("%q", base)})
	if view := m.View().Content; !strings.Contains(view, "derived from zzz_daily, revised from run "+id) {
		t.Fatalf("view %s", view)
	}
}
