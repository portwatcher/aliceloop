package cooktui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
)

// asking is an ask_user or ask_exe_dir request being answered, one
// question at a time.
type asking struct {
	req     clarify.Request
	reply   chan []clarify.Answer
	n       int
	answers []clarify.Answer
	// typing is true while the text field answers the question: a free
	// answer, a path, or "Type an answer…" picked from the options.
	typing bool
}

func (a *asking) question() clarify.Question { return a.req.Questions[a.n] }

func (m *Model) startAsking(q questionMsg) tea.Cmd {
	if len(q.req.Questions) == 0 {
		q.reply <- nil
		return nil
	}
	m.ask = &asking{req: q.req, reply: q.reply}
	header := fmt.Sprintf("? The cook asks (round %d)", q.req.Round)
	if q.req.Reason != "" {
		header += ": " + q.req.Reason
	}
	return tea.Sequence(tea.Println(m.st.accent.Render(header)), m.showQuestion())
}

// showQuestion prepares the widgets for the current question.
func (m *Model) showQuestion() tea.Cmd {
	a := m.ask
	q := a.question()
	m.err = ""
	if q.Kind == clarify.KindPath || len(q.Options) == 0 {
		a.typing = true
		m.input.Reset()
		m.input.Placeholder = map[bool]string{true: `C:\Games\Game\Game.exe`, false: "your answer"}[q.Kind == clarify.KindPath]
		return m.input.Focus()
	}
	a.typing = false
	opts := make([]option, 0, len(q.Options)+2)
	for _, o := range q.Options {
		opts = append(opts, option{label: o.Label, desc: o.Description, kind: optValue})
	}
	opts = append(opts, option{label: "Type an answer…", kind: optType}, option{label: "Skip", kind: optSkip})
	m.choice = newChoice(opts, q.MultiSelect)
	return nil
}

// answerKey handles a key while a question is shown.
func (m *Model) answerKey(msg tea.KeyPressMsg) tea.Cmd {
	a := m.ask
	q := a.question()
	k := msg.String()
	if a.typing {
		if k == "esc" && len(q.Options) > 0 {
			return m.showQuestion()
		}
		if k != "enter" {
			_, cmd := m.forward(msg)
			return cmd
		}
		v := strings.TrimSpace(m.input.Value())
		if v == "" {
			return m.answered(clarify.Answer{ID: q.ID, Skipped: true})
		}
		if q.Kind == clarify.KindPath {
			v = strings.Trim(v, `"'`)
			if info, err := os.Stat(v); err != nil || !info.Mode().IsRegular() {
				m.err = "No such file: " + v
				return nil
			}
		}
		return m.answered(clarify.Answer{ID: q.ID, Text: v})
	}
	if !m.choice.key(k) {
		return nil
	}
	switch o := m.choice.current(); {
	case o.kind == optType:
		a.typing = true
		m.input.Reset()
		m.input.Placeholder = "your answer"
		return m.input.Focus()
	case o.kind == optSkip:
		return m.answered(clarify.Answer{ID: q.ID, Skipped: true})
	default:
		return m.answered(clarify.Answer{ID: q.ID, Selected: m.choice.selected()})
	}
}

// answered records one answer and moves on, replying after the last.
func (m *Model) answered(ans clarify.Answer) tea.Cmd {
	a := m.ask
	a.answers = append(a.answers, ans)
	text := "skipped"
	switch {
	case ans.Text != "":
		text = ans.Text
	case len(ans.Selected) > 0:
		text = strings.Join(ans.Selected, ", ")
	}
	printed := tea.Println(m.st.ok.Render("  ✔ ") + a.question().Question + " " + m.st.bold.Render(text))
	a.n++
	if a.n < len(a.req.Questions) {
		return tea.Sequence(printed, m.showQuestion())
	}
	a.reply <- clarify.Normalize(a.req, a.answers)
	m.ask = nil
	m.input.Blur()
	return printed
}

// presetPath answers path questions with the executable picked in the
// form and passes the others on.
type presetPath struct {
	path string
	next clarify.Clarifier
}

func (p presetPath) Ask(ctx context.Context, req clarify.Request) ([]clarify.Answer, error) {
	var rest []clarify.Question
	var out []clarify.Answer
	for _, q := range req.Questions {
		if q.Kind == clarify.KindPath {
			out = append(out, clarify.Answer{ID: q.ID, Text: p.path})
		} else {
			rest = append(rest, q)
		}
	}
	if len(rest) > 0 {
		more, err := p.next.Ask(ctx, clarify.Request{Round: req.Round, Reason: req.Reason, Questions: rest})
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return clarify.Normalize(req, out), nil
}

// View draws the current step below the lines already printed.
func (m *Model) View() tea.View {
	var b strings.Builder
	switch m.step {
	case stepDone:
		return tea.NewView("")
	case stepRunning:
		b.WriteString(m.runningView())
	default:
		if len(m.back) == 0 {
			b.WriteString(m.header() + "\n")
		}
		b.WriteString(m.formView())
	}
	if m.note != "" {
		b.WriteString(m.st.ok.Render("  "+m.note) + "\n")
	}
	if m.err != "" {
		b.WriteString(m.st.bad.Render(wrap("  "+m.err, m.width-2)) + "\n")
	}
	return tea.NewView(b.String())
}

func (m *Model) header() string {
	what := "new recipe"
	run := m.attachment(harness.AttachRun)
	switch {
	case m.cfg.DryRun:
		what = "dry run: a scripted model on the simulator, $0"
	case m.hasKind(harness.AttachRecipe) && run != nil:
		what = "derived from " + m.attachment(harness.AttachRecipe).Name + ", revised from run " + run.Name
	case run != nil:
		what = "revises from run " + run.Name
	case m.cfg.State == harness.DirContinue:
		what = "continues the recipe in this directory"
	case m.hasKind(harness.AttachRecipe):
		what = "derived from " + m.attachment(harness.AttachRecipe).Name
	}
	return m.st.box.Render(m.st.accent.Render("aliceloop cook") + "  " + m.st.bold.Render(m.cfg.Name) + "  " + m.st.muted.Render(what) + "\n" + m.st.muted.Render(m.cfg.Dir))
}

func (m *Model) formView() string {
	hint := func(s string) string { return m.st.muted.Render("  "+s) + "\n" }
	switch m.step {
	case stepPrompt:
		title := "What should the recipe do?"
		if r := m.attachment(harness.AttachRun); r != nil {
			title = "What should the cook fix? Run " + r.Name + " " + m.runOutcome(r)
		} else if a := m.attachment(harness.AttachRecipe); a != nil {
			title = "What should change from " + a.Name + "?"
		} else if m.cfg.State == harness.DirContinue {
			title = "What should the cook add or fix?"
		}
		s := m.st.bold.Render(title) + "\n" + m.prompt.View() + "\n" + m.attachmentsView() +
			hint("Enter starts · Shift+Enter, Ctrl+J or \\ then Enter: new line · Ctrl-C quits") +
			hint("Paste or drag files in: a recipe to derive from, a run's evidence directory to revise from, a .md/.txt task, screenshots, the game's .exe, routes")
		if m.cfg.DryRun {
			s += hint("The scripted model follows its own script whatever the text says.")
		}
		return s
	case stepGame:
		return m.st.bold.Render("The game's executable") + "\n" + m.choice.view(m.st) + hint("↑/↓ choose · Enter picks · Esc back")
	case stepGamePath:
		return m.st.bold.Render("Path of the game's executable") + "\n" + m.input.View() + "\n" + hint("Enter picks · Esc back")
	case stepBudget:
		warn := fmt.Sprintf("Cooking spends money: every model request (%s) is charged against this budget, and the cook launches the game and sends it real input. Other caps: %s. Ctrl-C stops; aliceloop cook --resume continues.",
			firstNonEmpty(m.cfg.Model, "the configured model"), firstNonEmpty(m.cfg.CapsLine, "the defaults"))
		if m.cfg.Unmetered {
			warn = fmt.Sprintf("The model is %s: the ledger meters none of its turns, so this budget is required but not reached; the plan's quota is the cost. The cook launches the game and sends it real input. Other caps, which still hold: %s. Ctrl-C stops; aliceloop cook --resume continues.",
				firstNonEmpty(m.cfg.Model, "a coding agent's subscription"), firstNonEmpty(m.cfg.CapsLine, "the defaults"))
		}
		if m.cfg.DryRun {
			warn = "Dry run: nothing is billed. The spend is simulated on a temporary ledger, and the input goes to the simulator."
		}
		return m.st.bold.Render("Budget in US dollars") + "\n" + m.st.warn.Render(wrap("  ⚠ "+warn, m.width-2)) + "\n" + m.input.View() + "\n" +
			hint("Enter starts the cook · Esc back")
	}
	return ""
}

// attachmentsView lists the attachments under the prompt box.
func (m *Model) attachmentsView() string {
	var b strings.Builder
	for _, a := range m.plan.Attachments {
		what := map[string]string{"recipe": "base recipe", "run": "run evidence", "text": "task text", "image": "reference image", "executable": "game executable", "file": "file for the recipe"}[a.Kind]
		fmt.Fprintf(&b, "  %s %s %s\n", m.st.accent.Render("📎 "+a.Name), m.st.muted.Render(what), m.st.muted.Render(a.Path))
	}
	return b.String()
}

// runOutcome says how an attached run ended ("failed at entry X, node Y:
// reason", "passed."), reading its run.json once.
func (m *Model) runOutcome(a *harness.Attachment) string {
	if s, ok := m.runs[a.Path]; ok {
		return s
	}
	r, err := harness.ReadRun(a.Path)
	f := r.Stop()
	var s string
	switch {
	case err != nil:
		s = "could not be read: " + err.Error()
	case r.Passed:
		s = "passed."
	case f == nil:
		s = "failed: " + firstNonEmpty(r.Error, "no reason recorded")
	case f.Entry == "":
		s = "failed at the start check: " + f.Reason
	default:
		s = "failed at entry " + f.Entry
		if f.Node != "" {
			s += ", node " + f.Node
		}
		s += ": " + firstNonEmpty(f.Reason, "no reason recorded")
	}
	if m.runs == nil {
		m.runs = map[string]string{}
	}
	m.runs[a.Path] = s
	return s
}

func (m *Model) runningView() string {
	var b strings.Builder
	if a := m.ask; a != nil {
		q := a.question()
		head := ""
		if q.Header != "" {
			head = "[" + q.Header + "] "
		}
		fmt.Fprintf(&b, "%s %s%s\n", m.st.accent.Render(fmt.Sprintf("%d/%d", a.n+1, len(a.req.Questions))), m.st.muted.Render(head), m.st.bold.Render(q.Question))
		switch {
		case a.typing && q.Kind == clarify.KindPath:
			b.WriteString(m.input.View() + "\n" + m.st.muted.Render("  the full path of the file · empty skips") + "\n")
		case a.typing:
			b.WriteString(m.input.View() + "\n" + m.st.muted.Render("  Enter answers · empty skips") + "\n")
		default:
			b.WriteString(m.choice.view(m.st))
			if q.MultiSelect {
				b.WriteString(m.st.muted.Render("  ↑/↓ choose · Space toggles · Enter answers") + "\n")
			} else {
				b.WriteString(m.st.muted.Render("  ↑/↓ choose · Enter answers") + "\n")
			}
		}
	}
	c, caps := m.meter.Counters, m.meter.Caps
	state := "cooking"
	if m.stopping {
		state = "stopping"
	} else if m.ask != nil {
		state = "waiting for your answer"
	}
	line := fmt.Sprintf("%s %s · $%.2f/$%.2f · calls %d/%d · inputs %d/%d", m.spin.View(), state, c.SpentUSD, caps.BudgetUSD, c.ToolCalls, caps.MaxToolCalls, c.Inputs, caps.MaxInputs)
	if caps.TimeoutS > 0 {
		line += " · " + (time.Duration(caps.TimeoutS) * time.Second).String() + " cap"
	}
	b.WriteString(m.st.accent.Render(line) + m.st.muted.Render(" · Ctrl-C stops") + "\n")
	return b.String()
}

// logLine styles one progress line of the cook.
func (m *Model) logLine(s string) string {
	switch {
	case strings.Contains(s, "refused") || strings.Contains(s, "failed"):
		return m.st.warn.Render(s)
	case strings.HasPrefix(s, "cook "):
		return m.st.bold.Render(s)
	}
	return s
}

// wrap breaks s at spaces to lines of at most w columns.
func wrap(s string, w int) string {
	if w < 20 {
		return s
	}
	var out, line []string
	n := 0
	for _, word := range strings.Fields(s) {
		if n > 0 && n+1+len([]rune(word)) > w {
			out = append(out, strings.Join(line, " "))
			line, n = nil, 2
			word = "  " + word
		}
		if n > 0 {
			n++
		}
		line = append(line, word)
		n += len([]rune(word))
	}
	return strings.Join(append(out, strings.Join(line, " ")), "\n")
}
