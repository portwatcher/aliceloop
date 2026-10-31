// Package cooktui is the interactive terminal flow of `aliceloop cook`
// (docs/harness.md): a prompt box for what the recipe should do that takes
// files pasted or dragged onto it as attachments (a base recipe, a run's
// evidence, task texts, reference images, the game's executable, other
// files), picks for the game's executable and the budget, then the running
// cook with one line per tool call, a live meter, ask_user questions
// answered inline and the end status.
//
// The flow is a Bubble Tea model. The cook itself is the caller's RunFunc,
// so the model runs headless in tests: feed it messages, read its view.
package cooktui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
)

// Config is what the command knows before the flow starts.
type Config struct {
	// Dir is the recipe directory (absolute) and Name the recipe's name.
	Dir  string
	Name string
	// State is harness.DirNew or harness.DirContinue.
	State string
	// Attachments are --attach, typed already; Game is --game, which
	// skips the executable pick.
	Attachments []harness.Attachment
	Game        string
	// BudgetUSD is the default budget; CapsLine describes the other caps
	// ("200 tool calls, 60 inputs, 2h").
	BudgetUSD float64
	CapsLine  string
	// Caps seed the meter until the cook reports its own.
	Caps harness.CapsView
	// Model names the model and how it is reached, for the cost warning.
	// Unmetered is a coding agent's subscription (llm_provider
	// claude_code or codex): the ledger prices none of its turns.
	Model     string
	Unmetered bool
	// Attach types a path pasted or dragged onto the prompt
	// (harness.Attacher); Installed says whether a pasted bare word is an
	// installed recipe's name or a run id.
	Attach    func(path string) (harness.Attachment, error)
	Installed func(name string) bool
	// Remembered is the executable games.json holds for the game of the
	// base recipe (base "" means the recipe in Dir), if any.
	Remembered func(base string) (gameID, exe string)
	// DryRun runs the scripted model at $0: the prompt is prefilled with
	// Task, attachments are refused and the executable pick is skipped.
	DryRun bool
	Task   string
	Run    RunFunc
}

// Plan is what the person chose.
type Plan struct {
	Task        string
	Attachments []harness.Attachment
	Game        string
	BudgetUSD   float64
}

// Hooks connect a running cook to the flow: progress lines, harness events
// and the questions it asks.
type Hooks struct {
	Out       io.Writer
	Observe   func(harness.Event)
	Clarifier clarify.Clarifier
}

// Result is how the cook ended.
type Result struct {
	Status, Cap, Reason string
	Session, SessionDir string
	RecipeDir           string
}

// RunFunc runs the cook the plan describes until it ends.
type RunFunc func(ctx context.Context, p Plan, h Hooks) (Result, error)

// ErrCancelled is returned when the person leaves the flow before the cook
// starts.
var ErrCancelled = errors.New("cancelled before the cook started")

// Run shows the flow on the terminal (in, out) and returns the cook's
// result. It waits for a cook still saving when the person quits.
func Run(ctx context.Context, cfg Config, in io.Reader, out io.Writer, opts ...tea.ProgramOption) (Result, error) {
	m := New(ctx, cfg)
	p := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithInput(in), tea.WithOutput(out), tea.WithContext(ctx), tea.WithoutSignalHandler()}, opts...)...)
	m.bridge.send = p.Send
	final, err := p.Run()
	m.bridge.wait(10 * time.Second)
	fm, ok := final.(*Model)
	if !ok {
		fm = m
	}
	if fm.result != nil {
		return *fm.result, fm.runErr
	}
	if err != nil && !errors.Is(err, tea.ErrProgramKilled) {
		return Result{}, err
	}
	return Result{}, ErrCancelled
}

// IsTerminal reports whether both streams are terminals the flow can use.
func IsTerminal(in, out *os.File) bool { return clarify.IsTerminal(in) && clarify.IsTerminal(out) }

// bridge carries messages from the cook's goroutine into the program.
type bridge struct {
	mu   sync.Mutex
	send func(tea.Msg)
	done chan struct{}
}

func (b *bridge) post(msg tea.Msg) {
	b.mu.Lock()
	send := b.send
	b.mu.Unlock()
	if send != nil {
		send(msg)
	}
}

func (b *bridge) started() { b.done = make(chan struct{}) }

func (b *bridge) finished() {
	if b.done != nil {
		close(b.done)
	}
}

func (b *bridge) wait(d time.Duration) {
	if b.done == nil {
		return
	}
	select {
	case <-b.done:
	case <-time.After(d):
	}
}

// Messages from the cook.
type (
	logMsg      string
	meterMsg    harness.Event
	questionMsg struct {
		req   clarify.Request
		reply chan []clarify.Answer
	}
	doneMsg struct {
		res Result
		err error
	}
)

// lineWriter turns the cook's progress output into one message per line.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	post func(tea.Msg)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := strings.TrimRight(string(w.buf[:i]), "\r"); line != "" {
			w.post(logMsg(line))
		}
		w.buf = w.buf[i+1:]
	}
}

// clarifier asks the cook's questions in the flow and waits for the
// answers.
type clarifier struct{ post func(tea.Msg) }

func (c clarifier) Ask(ctx context.Context, req clarify.Request) ([]clarify.Answer, error) {
	reply := make(chan []clarify.Answer, 1)
	c.post(questionMsg{req: req, reply: reply})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case a := <-reply:
		return a, nil
	}
}
