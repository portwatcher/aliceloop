package cooktui

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/portwatcher/aliceloop/pkg/harness"
)

// Steps of the flow, in order.
type step int

const (
	stepPrompt step = iota
	stepGame
	stepGamePath
	stepBudget
	stepRunning
	stepDone
)

// Model is the flow. Its fields are unexported; drive it with messages.
type Model struct {
	ctx    context.Context
	cfg    Config
	st     styles
	width  int
	step   step
	back   []step
	prompt textarea.Model
	input  textinput.Model
	choice choice
	plan   Plan
	err    string
	note   string
	// runs are the attached runs' outcomes, read once by path.
	runs map[string]string

	bridge   *bridge
	cancel   context.CancelFunc
	spin     spinner.Model
	meter    harness.Event
	stopping bool
	ask      *asking
	result   *Result
	runErr   error
}

// New makes the flow; Run shows it on a terminal.
func New(ctx context.Context, cfg Config) *Model {
	m := &Model{ctx: ctx, cfg: cfg, st: newStyles(true), width: 80, bridge: &bridge{}}
	m.prompt = textarea.New()
	m.prompt.Placeholder = "Describe what the recipe should do, e.g. claim the daily rewards and spend the stamina on the Liyue domain"
	m.prompt.ShowLineNumbers = false
	m.prompt.Prompt = "│ "
	m.prompt.SetHeight(4)
	m.prompt.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "ctrl+j", "alt+enter"))
	if cfg.DryRun {
		m.prompt.SetValue(cfg.Task)
	}
	m.prompt.Focus()
	m.input = textinput.New()
	m.spin = spinner.New(spinner.WithSpinner(spinner.MiniDot))
	m.plan = Plan{Attachments: append([]harness.Attachment(nil), cfg.Attachments...), Game: cfg.Game, BudgetUSD: cfg.BudgetUSD}
	m.meter.Caps = cfg.Caps
	m.meter.Caps.BudgetUSD = cfg.BudgetUSD
	m.resize(80)
	return m
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(textarea.Blink, tea.RequestBackgroundColor)
}

func (m *Model) resize(w int) {
	m.width = w
	m.prompt.SetWidth(max(20, w-2))
	m.input.SetWidth(max(20, w-6))
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width)
		return m, nil
	case tea.BackgroundColorMsg:
		m.st = newStyles(msg.IsDark())
		return m, nil
	case logMsg:
		return m, tea.Println(m.logLine(string(msg)))
	case meterMsg:
		m.meter = harness.Event(msg)
		return m, nil
	case questionMsg:
		return m, m.startAsking(msg)
	case doneMsg:
		return m, m.finish(msg)
	case spinner.TickMsg:
		if m.step != stepRunning {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case tea.PasteMsg:
		if m.step == stepPrompt {
			if paths := pastedPaths(msg.Content, m.exists); paths != nil {
				m.attach(paths)
				return m, nil
			}
		}
		return m.forward(msg)
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m.forward(msg)
}

// forward passes a message to the focused field.
func (m *Model) forward(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case m.step == stepPrompt:
		m.prompt, cmd = m.prompt.Update(msg)
	case m.ask != nil && m.ask.typing, m.step == stepGamePath, m.step == stepBudget:
		m.input, cmd = m.input.Update(msg)
	}
	return m, cmd
}

func (m *Model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		return m, m.interrupt()
	}
	if m.step == stepRunning {
		if m.ask != nil {
			return m, m.answerKey(msg)
		}
		return m, nil
	}
	if k == "esc" && len(m.back) > 0 {
		m.err = ""
		prev := m.back[len(m.back)-1]
		m.back = m.back[:len(m.back)-1]
		return m, m.enter(prev)
	}
	switch m.step {
	case stepPrompt:
		return m.promptKey(msg)
	case stepGame:
		if !m.choice.key(k) {
			return m, nil
		}
		return m, m.picked()
	case stepGamePath, stepBudget:
		if k != "enter" {
			return m.forward(msg)
		}
		return m, m.submitInput()
	}
	return m, nil
}

// promptKey handles the prompt box: Enter submits, a trailing backslash
// continues on a new line, Backspace in an empty box removes the last
// attachment, and file references typed or dragged in as keystrokes
// become attachments on Enter.
func (m *Model) promptKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	v := m.prompt.Value()
	switch {
	case k == "backspace" && v == "" && len(m.plan.Attachments) > 0:
		last := m.plan.Attachments[len(m.plan.Attachments)-1]
		m.plan.Attachments = m.plan.Attachments[:len(m.plan.Attachments)-1]
		m.note, m.err = "Removed "+last.Name+".", ""
		return m, nil
	case k != "enter":
		m.note = ""
		return m.forward(msg)
	case strings.HasSuffix(v, "\\"):
		// For terminals that send Shift+Enter as Enter.
		m.prompt.SetValue(strings.TrimSuffix(v, "\\") + "\n")
		return m, nil
	}
	if rest, paths := typedPaths(v, m.exists); len(paths) > 0 {
		// Attach them and let the person read the list before starting.
		m.prompt.SetValue(rest)
		m.attach(paths)
		return m, nil
	}
	m.err = ""
	if strings.TrimSpace(v) == "" && !m.hasKind(harness.AttachText) {
		m.err = "Describe what the recipe should do (or attach a task file)."
		return m, nil
	}
	if m.cfg.DryRun && len(m.plan.Attachments) > 0 {
		m.err = "The dry run follows a fixed script and takes no attachments; Backspace on the empty box removes them."
		return m, nil
	}
	m.plan.Task = strings.TrimSpace(v)
	m.prompt.Blur()
	printed := []tea.Cmd{m.done("Task", firstNonEmpty(firstLine(m.plan.Task), "(the attached text)"))}
	for _, a := range m.plan.Attachments {
		printed = append(printed, m.done("Attached", a.Kind+" "+a.Name))
	}
	return m, m.next(tea.Sequence(printed...))
}

// exists says whether p names something attachable: a file or directory,
// or an installed recipe's name.
func (m *Model) exists(p string) (string, bool) {
	if r, ok := statPath(p); ok {
		return r, true
	}
	if m.cfg.Installed != nil && m.cfg.Installed(p) {
		return p, true
	}
	return "", false
}

// attach types each path and adds it to the plan.
func (m *Model) attach(paths []string) {
	var errs, names []string
	for _, p := range paths {
		if m.cfg.Attach == nil {
			errs = append(errs, "attachments are not available here")
			break
		}
		a, err := m.cfg.Attach(p)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if m.attached(a.Path) {
			continue
		}
		m.plan.Attachments = append(m.plan.Attachments, a)
		names = append(names, a.Name)
	}
	m.err, m.note = strings.Join(errs, "; "), ""
	if len(names) > 0 {
		m.note = "Attached " + strings.Join(names, ", ") + ". Enter starts; Backspace on the empty box removes the last one."
	}
}

func (m *Model) attached(path string) bool {
	for _, a := range m.plan.Attachments {
		if a.Path == path {
			return true
		}
	}
	return false
}

func (m *Model) hasKind(kind string) bool { return m.attachment(kind) != nil }

func (m *Model) attachment(kind string) *harness.Attachment {
	for i := range m.plan.Attachments {
		if m.plan.Attachments[i].Kind == kind {
			return &m.plan.Attachments[i]
		}
	}
	return nil
}

// interrupt is Ctrl-C: it leaves the form, stops a running cook (a second
// press leaves without waiting) and quits once the cook has ended.
func (m *Model) interrupt() tea.Cmd {
	switch {
	case m.step < stepRunning:
		m.step = stepDone
		return tea.Quit
	case m.step == stepRunning && !m.stopping:
		m.stopping = true
		m.cancel()
		return tea.Println(m.st.warn.Render("Stopping: the cook saves its session; aliceloop cook --resume continues. Ctrl-C again leaves at once."))
	default:
		return tea.Quit
	}
}

// next moves past the current step to the first one that applies.
func (m *Model) next(printed tea.Cmd) tea.Cmd {
	from := m.step
	for s := m.step + 1; ; s++ {
		if m.applies(s) {
			m.back = append(m.back, from)
			return tea.Sequence(printed, m.enter(s))
		}
	}
}

func (m *Model) applies(s step) bool {
	switch s {
	case stepGame:
		return !m.cfg.DryRun && m.cfg.Game == "" && !m.hasKind(harness.AttachExecutable)
	case stepGamePath:
		return false
	}
	return true
}

// enter shows step s.
func (m *Model) enter(s step) tea.Cmd {
	m.step, m.err, m.note = s, "", ""
	switch s {
	case stepPrompt:
		return m.prompt.Focus()
	case stepGame:
		var opts []option
		if id, exe := m.remembered(); exe != "" {
			opts = append(opts, option{label: "Use " + exe, desc: "remembered for " + id, value: exe, kind: optValue})
		}
		opts = append(opts, option{label: "Type the executable's path…", kind: optType},
			option{label: "Later", desc: "the model asks when it launches the game", kind: optSkip})
		m.choice = newChoice(opts, false)
		m.plan.Game = ""
	case stepGamePath:
		m.input.Reset()
		m.input.Placeholder = `C:\Games\Game\Game.exe`
		return m.input.Focus()
	case stepBudget:
		m.input.Reset()
		m.input.Placeholder = ""
		m.input.SetValue(strconv.FormatFloat(m.plan.BudgetUSD, 'f', 2, 64))
		m.input.CursorEnd()
		return m.input.Focus()
	case stepRunning:
		return m.start()
	}
	return nil
}

// remembered is the executable games.json holds for the base recipe's
// game, or the game of the recipe being continued.
func (m *Model) remembered() (string, string) {
	if m.cfg.Remembered == nil {
		return "", ""
	}
	base := ""
	if a := m.attachment(harness.AttachRecipe); a != nil {
		base = a.Path
	}
	return m.cfg.Remembered(base)
}

// picked handles Enter on the game list.
func (m *Model) picked() tea.Cmd {
	o := m.choice.current()
	if o.kind == optType {
		m.back = append(m.back, stepGame)
		return m.enter(stepGamePath)
	}
	m.plan.Game = o.value
	return m.next(m.done("Game", firstNonEmpty(o.value, "asked when the model launches it")))
}

// submitInput handles Enter in a text field of the form.
func (m *Model) submitInput() tea.Cmd {
	v := strings.Trim(strings.TrimSpace(m.input.Value()), `"'`)
	switch m.step {
	case stepGamePath:
		if r, ok := statPath(v); ok {
			v = r
		}
		if info, err := os.Stat(v); err != nil || !info.Mode().IsRegular() {
			m.err = "No such file: " + v
			return nil
		}
		m.plan.Game = v
		m.back = m.back[:len(m.back)-1]
		m.step = stepGame
		return m.next(m.done("Game", v))
	case stepBudget:
		f, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64)
		if err != nil || f <= 0 {
			m.err = "The budget is a positive number of dollars."
			return nil
		}
		m.plan.BudgetUSD = f
		m.meter.Caps.BudgetUSD = f
		budget := fmt.Sprintf("$%.2f", f)
		if m.cfg.DryRun {
			budget += " (simulated)"
		}
		return m.next(m.done("Budget", budget))
	}
	return nil
}

// done prints a finished step above the flow.
func (m *Model) done(label, value string) tea.Cmd {
	return tea.Println(m.st.ok.Render("✔ ") + m.st.bold.Render(label) + " " + value)
}

// start runs the cook in the background.
func (m *Model) start() tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	plan, run, br := m.plan, m.cfg.Run, m.bridge
	hooks := Hooks{
		Out:       &lineWriter{post: br.post},
		Observe:   func(e harness.Event) { br.post(meterMsg(e)) },
		Clarifier: clarifier{post: br.post},
	}
	if plan.Game != "" {
		hooks.Clarifier = presetPath{path: plan.Game, next: hooks.Clarifier}
	}
	br.started()
	cook := func() tea.Msg {
		defer br.finished()
		defer cancel()
		res, err := run(ctx, plan, hooks)
		return doneMsg{res: res, err: err}
	}
	return tea.Batch(cook, m.spin.Tick)
}

// finish prints how the cook ended and quits.
func (m *Model) finish(d doneMsg) tea.Cmd {
	m.step, m.ask = stepDone, nil
	m.result, m.runErr = &d.res, d.err
	r := d.res
	var lines []string
	switch {
	case d.err != nil && r.Status == "":
		lines = append(lines, m.st.bad.Render("✘ the cook did not start: ")+d.err.Error())
	case r.Status == harness.StatusVerified:
		lines = append(lines, m.st.ok.Render("✔ verified")+" every done criterion holds")
	default:
		why := r.Status
		if r.Cap != "" {
			why += " (" + r.Cap + ")"
		}
		lines = append(lines, m.st.warn.Render("■ "+why)+" "+r.Reason)
	}
	if r.RecipeDir != "" {
		lines = append(lines, "  recipe   "+r.RecipeDir, "  record   "+joinPath(r.RecipeDir, harness.RecordFile))
	}
	if r.SessionDir != "" {
		lines = append(lines, "  session  "+r.SessionDir)
	}
	if r.Status != "" && r.Status != harness.StatusVerified && !m.cfg.DryRun {
		lines = append(lines, m.st.muted.Render("  aliceloop cook "+quoteArg(r.RecipeDir)+" --resume continues it"))
	}
	return tea.Sequence(tea.Println(strings.Join(lines, "\n")), tea.Quit)
}

func firstLine(s string) string {
	line, rest, _ := strings.Cut(s, "\n")
	if rest != "" {
		line += " …"
	}
	return line
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func joinPath(dir, file string) string {
	return strings.TrimRight(dir, `\/`) + string(os.PathSeparator) + file
}

func quoteArg(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}
