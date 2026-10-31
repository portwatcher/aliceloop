// Package deps is what AliceLoop needs installed beside its own binary:
// the MaaFramework runtime, the OCR and classifier models, Windows input
// drivers and, for the desktop window, the operating system's webview.
// Each Dependency has a fast Check (is it there and usable, and which
// version) and an idempotent Install that
// does nothing when the check passes. Manager runs the checks and one
// installation at a time for the console; `aliceloop runtime install` and
// `doctor` use the same dependencies.
package deps

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Status is one dependency's check.
type Status struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Required: the console refuses runs and cooks without it.
	Required bool   `json:"required"`
	OK       bool   `json:"ok"`
	Version  string `json:"version,omitempty"`
	Path     string `json:"path,omitempty"`
	// Detail says why the check failed, or what it found.
	Detail string `json:"detail,omitempty"`
	// URL is where a person gets it by hand.
	URL string `json:"url,omitempty"`
	// Manual: the console's installation leaves it to the person (the
	// webview, which the console itself is already shown in).
	Manual bool `json:"manual,omitempty"`
	// RestartRequired keeps the gate closed without installing again.
	RestartRequired bool `json:"restart_required,omitempty"`
}

// Progress is a running installation's latest step.
type Progress struct {
	Dep     string `json:"dep"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
}

// Dependency is one thing to check and install.
type Dependency interface {
	Check(ctx context.Context) Status
	// Install does nothing when Check passes; otherwise it installs or
	// repairs the dependency, reporting through progress.
	Install(ctx context.Context, progress func(Progress)) error
}

// State is every dependency's latest check and the installation's.
type State struct {
	Deps []Status `json:"deps"`
	// Ready: every required dependency passed its check.
	Ready      bool      `json:"ready"`
	Installing bool      `json:"installing"`
	Progress   *Progress `json:"progress,omitempty"`
	// Error is why the last installation failed.
	Error   string    `json:"error,omitempty"`
	Checked time.Time `json:"checked"`
}

// Missing names the required dependencies that failed their check.
func (s State) Missing() []string {
	var out []string
	for _, d := range s.Deps {
		if d.Required && !d.OK {
			out = append(out, d.Title)
		}
	}
	return out
}

// MissingError is a required dependency's failed check, said the same way
// by `run`, the console's run and its gate: what is missing, why, and how
// to install it.
type MissingError struct {
	Deps []Status
}

func (e *MissingError) Error() string {
	var parts []string
	for _, d := range e.Deps {
		parts = append(parts, d.Title+" ("+d.Detail+")")
	}
	onlyRestart := len(e.Deps) > 0
	for _, d := range e.Deps {
		onlyRestart = onlyRestart && d.RestartRequired
	}
	if onlyRestart {
		return "dependencies require a Windows restart: " + strings.Join(parts, ", ") + "; restart Windows and reopen AliceLoop"
	}
	actionable := false
	for _, d := range e.Deps {
		actionable = actionable || (!d.Manual && !d.RestartRequired)
	}
	if !actionable {
		return "dependencies unavailable: " + strings.Join(parts, ", ") + "; resolve the reported system or device problem"
	}
	return "dependencies missing: " + strings.Join(parts, ", ") + `; install them with "aliceloop runtime install" or the console's 安装依赖, then try again`
}

// Missing is a MissingError for the required dependencies among sts that
// failed their checks, or nil when none did.
func Missing(sts []Status) error {
	var bad []Status
	for _, d := range sts {
		if d.Required && !d.OK {
			bad = append(bad, d)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return &MissingError{Deps: bad}
}

// Require checks every dependency and returns Missing of the result: what
// a run checks before it touches a game.
func Require(ctx context.Context, list []Dependency) error {
	sts := make([]Status, 0, len(list))
	for _, d := range list {
		sts = append(sts, d.Check(ctx))
	}
	return Missing(sts)
}

// Manager checks the dependencies and runs one installation at a time.
type Manager struct {
	deps []Dependency
	// OnChange receives every new state; it must not block.
	OnChange func(State)

	mu        sync.Mutex
	state     State
	done      chan struct{} // the running installation's, nil when none
	published time.Time
}

func NewManager(deps ...Dependency) *Manager {
	return &Manager{deps: deps, state: State{Deps: []Status{}}}
}

// State is the latest state, checked or not.
func (m *Manager) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.copyState()
}

func (m *Manager) copyState() State {
	st := m.state
	st.Deps = append([]Status(nil), m.state.Deps...)
	if m.state.Progress != nil {
		p := *m.state.Progress
		st.Progress = &p
	}
	return st
}

func (m *Manager) checkAll(ctx context.Context) []Status {
	out := make([]Status, 0, len(m.deps))
	for _, d := range m.deps {
		out = append(out, d.Check(ctx))
	}
	return out
}

func ready(sts []Status) bool {
	for _, s := range sts {
		if s.Required && !s.OK {
			return false
		}
	}
	return true
}

// Check runs every check and publishes the result.
func (m *Manager) Check(ctx context.Context) State {
	sts := m.checkAll(ctx)
	m.mu.Lock()
	m.state.Deps, m.state.Ready, m.state.Checked = sts, ready(sts), time.Now()
	st := m.copyState()
	m.mu.Unlock()
	m.publish(st)
	return st
}

// Ready reports whether the required dependencies are present, from a
// new check unless an installation runs: something may have been
// installed since (by `aliceloop runtime install`) or damaged.
func (m *Manager) Ready(ctx context.Context) (bool, State) {
	st := m.State()
	if !st.Installing {
		st = m.Check(ctx)
	}
	return st.Ready && !st.Installing, st
}

// Install starts installing what fails its check, or joins the
// installation already running, and returns a channel closed when it
// ends. A start where every check passes installs nothing and never
// reports Installing. ctx bounds the installation, not the caller's wait.
func (m *Manager) Install(ctx context.Context) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done != nil {
		return m.done
	}
	done := make(chan struct{})
	m.done = done
	go func() {
		defer close(done)
		m.install(ctx)
	}()
	return done
}

func (m *Manager) install(ctx context.Context) {
	sts := m.checkAll(ctx)
	var todo []int
	for i, s := range sts {
		if !s.OK && !s.Manual && !s.RestartRequired {
			todo = append(todo, i)
		}
	}
	m.mu.Lock()
	m.state.Deps, m.state.Ready, m.state.Checked = sts, ready(sts), time.Now()
	if len(todo) > 0 {
		m.state.Installing, m.state.Error, m.state.Progress = true, "", nil
	}
	st := m.copyState()
	m.mu.Unlock()
	m.publish(st)
	var failure string
	for _, i := range todo {
		name := sts[i].Name
		err := m.deps[i].Install(ctx, func(p Progress) {
			p.Dep = name
			m.progress(p)
		})
		if err != nil {
			failure = sts[i].Title + ": " + err.Error()
			break
		}
	}
	if len(todo) > 0 {
		sts = m.checkAll(ctx)
	}
	m.mu.Lock()
	m.state.Deps, m.state.Ready, m.state.Checked = sts, ready(sts), time.Now()
	m.state.Installing, m.state.Progress, m.state.Error = false, nil, failure
	m.done = nil
	st = m.copyState()
	m.mu.Unlock()
	m.publish(st)
}

// progress records p and publishes it at most every 150 ms within a
// stage, so a download does not flood the stream.
func (m *Manager) progress(p Progress) {
	m.mu.Lock()
	prev := m.state.Progress
	m.state.Progress = &p
	now := time.Now()
	if prev != nil && prev.Stage == p.Stage && prev.Dep == p.Dep && now.Sub(m.published) < 150*time.Millisecond && (p.Total == 0 || p.Done < p.Total) {
		m.mu.Unlock()
		return
	}
	m.published = now
	st := m.copyState()
	m.mu.Unlock()
	m.publish(st)
}

func (m *Manager) publish(st State) {
	if m.OnChange != nil {
		m.OnChange(st)
	}
}

// Running is the running installation's channel, closed when it ends, or
// nil when none runs.
func (m *Manager) Running() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done == nil {
		return nil
	}
	return m.done
}
