package webui

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// CookRequest is a cook as the Cook page starts it.
type CookRequest struct {
	RecipeDir string
	TaskBook  string
	// Attachments are typed by harness.Attach (a base recipe, task texts,
	// reference images, the game's executable, files for the recipe).
	Attachments []harness.Attachment
	DryRun      bool
	Resume      bool
	Caps        harness.Caps
	ADB         string
}

// CookSetup returns a cook's harness options (backend, model, spend
// guard, games store, launcher, root) and what releases them. The console
// sets Out and Observe, and the Clarifier unless the setup answers itself
// (the dry run).
type CookSetup func(ctx context.Context, req CookRequest) (harness.Options, func(), error)

func (s *Server) realCook(_ context.Context, req CookRequest) (harness.Options, func(), error) {
	c, _, err := s.loadConfig()
	if err != nil {
		return harness.Options{}, nil, failf(http.StatusBadRequest, "configuration: "+err.Error())
	}
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	if req.DryRun {
		dir, err := s.dryRunDir()
		if err != nil {
			return harness.Options{}, nil, err
		}
		return maabackend.DryRun(rt, filepath.Join(dir, "menu_chain"), dir, req.Caps)
	}
	model, err := maabackend.Model(c)
	if err != nil {
		return harness.Options{}, nil, failf(http.StatusBadRequest, err.Error())
	}
	if _, _, err := maabackend.Quote(c); err != nil {
		return harness.Options{}, nil, failf(http.StatusBadRequest, err.Error())
	}
	backend := &maabackend.Backend{Runtime: rt, NewController: maabackend.LiveController(c, rt, req.ADB)}
	o := harness.Options{Root: s.cooksRoot(), RecipeDir: req.RecipeDir, TaskBook: req.TaskBook, Attachments: req.Attachments, Library: s.library(), Caps: req.Caps, Model: model,
		Backend: backend, Launcher: harness.ExecLauncher{}, Games: &harness.GameStore{Path: s.games().Path},
		OpenGuard: harness.SessionLedger(req.Caps.BudgetUSD, maabackend.Rates(c)...)}
	if req.Resume {
		if o.Resume, err = harness.ResumeDir([]string{s.cooksRoot(), filepath.Join(s.Home, "builds")}, req.RecipeDir, ""); err != nil {
			backend.Close()
			return o, nil, failf(http.StatusBadRequest, err.Error())
		}
	}
	return o, func() { backend.Close() }, nil
}

// buildStatus is GET /api/cooks/{id}.
type buildStatus struct {
	ID         string           `json:"id"`
	SessionDir string           `json:"session_dir"`
	RecipeDir  string           `json:"recipe_dir"`
	DryRun     bool             `json:"dry_run"`
	Model      string           `json:"model,omitempty"`
	BaseURL    string           `json:"base_url,omitempty"`
	State      string           `json:"state"`
	Cap        string           `json:"cap,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	Counters   harness.Counters `json:"counters"`
	Caps       harness.CapsView `json:"caps"`
	Question   *clarify.Request `json:"question,omitempty"`
	Started    time.Time        `json:"started"`
	Ended      *time.Time       `json:"ended,omitempty"`
}

type build struct {
	hub    *hub
	cancel context.CancelFunc
	broker *clarify.Broker
	b      *harness.Build
	mu     sync.Mutex
	st     buildStatus
}

func (b *build) status() buildStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st
}

func (b *build) running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.st.Ended == nil
}

func (b *build) update(f func(*buildStatus)) {
	b.mu.Lock()
	f(&b.st)
	b.mu.Unlock()
	b.hub.publish("status", b.status())
}

// liveBuild is the id of a running build; the caller holds s.mu.
func (s *Server) liveBuild() string {
	for id, b := range s.builds {
		if b.running() {
			return id
		}
	}
	return ""
}

type capsRequest struct {
	BudgetUSD      float64 `json:"budget_usd"`
	MaxToolCalls   int     `json:"max_tool_calls"`
	MaxInputs      *int    `json:"max_inputs"`
	TimeoutMinutes float64 `json:"timeout_minutes"`
}

type startCookRequest struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	Task string `json:"task"`
	// Attach are paths on this machine, typed like the terminal's pasted
	// files and --attach.
	Attach []string    `json:"attachments"`
	Game   string      `json:"game"`
	DryRun bool        `json:"dry_run"`
	Resume bool        `json:"resume"`
	ADB    string      `json:"adb"`
	Caps   capsRequest `json:"caps"`
}

var draftName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// buildRequest validates the page's request: a recipe directory (an
// absolute path, or a name under ~/.aliceloop/drafts) that a cook may
// write (harness.CheckRecipeDir), a task unless resuming, the attachments,
// the caps, and the game's executable when one is given.
func (s *Server) buildRequest(req startCookRequest) (CookRequest, string, error) {
	caps := harness.DefaultCaps()
	if c, _, err := s.loadConfig(); err == nil && c.BudgetUSD > 0 {
		caps.BudgetUSD = c.BudgetUSD
	}
	if req.Caps.BudgetUSD != 0 {
		caps.BudgetUSD = req.Caps.BudgetUSD
	}
	if req.Caps.MaxToolCalls != 0 {
		caps.MaxToolCalls = req.Caps.MaxToolCalls
	}
	if req.Caps.MaxInputs != nil {
		caps.MaxInputs = *req.Caps.MaxInputs
	}
	if req.Caps.TimeoutMinutes != 0 {
		caps.Timeout = time.Duration(req.Caps.TimeoutMinutes * float64(time.Minute))
	}
	if err := caps.Validate(); err != nil {
		return CookRequest{}, "", failf(http.StatusBadRequest, err.Error())
	}
	out := CookRequest{TaskBook: strings.TrimSpace(req.Task), DryRun: req.DryRun, Resume: req.Resume, Caps: caps, ADB: strings.TrimSpace(req.ADB)}
	if req.DryRun {
		return out, "", nil
	}
	switch dir := strings.Trim(strings.TrimSpace(req.Dir), `"'`); {
	case dir != "":
		if !filepath.IsAbs(dir) {
			return out, "", failf(http.StatusBadRequest, "the recipe directory must be an absolute path")
		}
		out.RecipeDir = filepath.Clean(dir)
	case draftName.MatchString(req.Name):
		out.RecipeDir = filepath.Join(s.Home, "drafts", req.Name)
	default:
		return out, "", failf(http.StatusBadRequest, "give a recipe name (letters, digits, _ . -) or an absolute directory")
	}
	for _, p := range req.Attach {
		a, err := harness.Attach(strings.Trim(strings.TrimSpace(p), `"'`), s.library())
		if err != nil {
			return out, "", failf(http.StatusBadRequest, err.Error())
		}
		out.Attachments = append(out.Attachments, a)
	}
	if !req.Resume {
		derive := false
		for _, a := range out.Attachments {
			derive = derive || a.Kind == harness.AttachRecipe
		}
		if _, err := harness.CheckRecipeDir(out.RecipeDir, derive); err != nil {
			return out, "", failf(http.StatusBadRequest, err.Error())
		}
	}
	if out.TaskBook == "" && !req.Resume && !hasText(out.Attachments) {
		return out, "", failf(http.StatusBadRequest, "describe what the recipe should do (the task)")
	}
	game := ""
	if strings.TrimSpace(req.Game) != "" {
		var err error
		if game, err = checkGamePath(req.Game); err != nil {
			return out, "", err
		}
	}
	return out, game, nil
}

// startBuild opens the session (so a bad option fails the request) and
// runs the loop in the background.
func (s *Server) startBuild(w http.ResponseWriter, r *http.Request) (any, error) {
	var req startCookRequest
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	br, game, err := s.buildRequest(req)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if id := s.liveBuild(); id != "" {
		s.mu.Unlock()
		return nil, &apiError{status: http.StatusConflict, msg: "a cook is running: one cook at a time", extra: map[string]any{"cook": id}}
	}
	if !br.DryRun && s.active != nil && !s.active.done() {
		id := s.active.status().ID
		s.mu.Unlock()
		return nil, &apiError{status: http.StatusConflict, msg: "a run is driving the game; stop it before a cook", extra: map[string]any{"running": id}}
	}
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(s.ctx)
	o, release, err := s.CookSetup(ctx, br)
	if err != nil {
		cancel()
		return nil, err
	}
	if release == nil {
		release = func() {}
	}
	bd := &build{hub: newHub(), cancel: cancel}
	bd.broker = &clarify.Broker{OnRequest: func(q clarify.Request) {
		bd.update(func(st *buildStatus) { st.Question = &q })
		bd.hub.publish("question", q)
	}}
	if o.Clarifier == nil {
		o.Clarifier = presetPath{path: game, next: bd.broker}
	}
	o.Out = &lineWriter{emit: func(line string) { bd.hub.publish("log", map[string]any{"at": time.Now(), "text": line}) }}
	o.Observe = bd.observe
	hb, err := harness.Open(o)
	if err != nil {
		release()
		cancel()
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	model, baseURL := o.Model.Name(), ""
	if e, ok := o.Model.(harness.Endpoint); ok {
		model, baseURL = e.Model, e.BaseURL
	}
	bd.b = hb
	bd.st = buildStatus{ID: hb.S.ID, SessionDir: hb.Dir, RecipeDir: hb.S.RecipeDir, DryRun: br.DryRun, Model: model, BaseURL: baseURL, State: harness.StatusRunning,
		Counters: hb.S.Counters, Caps: o.Caps.View(), Started: time.Now()}
	s.mu.Lock()
	s.builds[bd.st.ID] = bd
	s.wg.Add(1)
	s.mu.Unlock()
	bd.hub.publish("status", bd.status())
	go func() {
		defer s.wg.Done()
		defer release()
		defer cancel()
		_, err := hb.Run(ctx)
		hb.Close()
		bd.update(func(st *buildStatus) {
			now := time.Now()
			st.Ended, st.Question = &now, nil
			st.State, st.Cap, st.Reason = hb.Status()
			if err != nil {
				st.Reason = strings.TrimSpace(st.Reason + "; " + err.Error())
			}
		})
		bd.hub.close()
	}()
	return bd.status(), nil
}

// observe turns harness events into stream events and keeps the counters.
func (b *build) observe(e harness.Event) {
	b.mu.Lock()
	b.st.Counters, b.st.Caps = e.Counters, e.Caps
	b.mu.Unlock()
	meter := map[string]any{"counters": e.Counters, "caps": e.Caps}
	switch e.Kind {
	case harness.EventRound:
		calls := []map[string]any{}
		for _, c := range e.Round.Calls {
			calls = append(calls, map[string]any{"seq": c.Seq, "name": c.Name, "args": c.Args})
		}
		b.hub.publish("round", map[string]any{"n": e.Round.N, "at": e.Round.At, "text": e.Round.Text, "usage": e.Round.Usage,
			"spend_usd": e.Round.SpendUSD, "calls": calls, "meter": meter})
	case harness.EventCall:
		c := e.Call
		b.hub.publish("call", map[string]any{"seq": c.Seq, "name": c.Name, "args": c.Args, "summary": c.Summary, "result": clip(c.Result, 8<<10),
			"images": c.Images, "refused": c.Refused, "failed": c.Failed, "duration_s": c.Duration, "meter": meter})
	case harness.EventImage:
		b.hub.publish("image", map[string]any{"image": e.Image, "meter": meter})
	case harness.EventEnd:
		b.hub.publish("meter", meter)
	}
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// presetPath answers path questions (the game's executable) with the path
// given on the page and passes every other question to next.
type presetPath struct {
	path string
	next clarify.Clarifier
}

func (p presetPath) Ask(ctx context.Context, req clarify.Request) ([]clarify.Answer, error) {
	var rest []clarify.Question
	var out []clarify.Answer
	for _, q := range req.Questions {
		if q.Kind == clarify.KindPath && p.path != "" {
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

// lineWriter turns the build's progress output into one event per line.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		if line := strings.TrimRight(string(w.buf[:i]), "\r"); line != "" {
			w.emit(line)
		}
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (s *Server) build(id string) (*build, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.builds[id]; b != nil {
		return b, nil
	}
	return nil, failf(http.StatusNotFound, "no cook "+id+" in this console")
}

// answer submits the page's answers to the pending question; a path
// answer must name an existing file.
func (s *Server) answer(w http.ResponseWriter, r *http.Request) (any, error) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var req struct {
		Round   int              `json:"round"`
		Answers []clarify.Answer `json:"answers"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	pending := bd.broker.Pending()
	if pending == nil {
		return nil, failf(http.StatusConflict, "no question is waiting")
	}
	for _, q := range pending.Questions {
		if q.Kind != clarify.KindPath {
			continue
		}
		for i, a := range req.Answers {
			if a.ID == q.ID && !a.Skipped && strings.TrimSpace(a.Text) != "" {
				if req.Answers[i].Text, err = checkGamePath(a.Text); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := bd.broker.Submit(req.Round, req.Answers); err != nil {
		return nil, failf(http.StatusConflict, err.Error())
	}
	bd.update(func(st *buildStatus) { st.Question = nil })
	bd.hub.publish("answered", map[string]any{"round": req.Round, "answers": clarify.Normalize(*pending, req.Answers)})
	return bd.status(), nil
}

var errNotRunning = errors.New("the cook has ended")

func (s *Server) stopBuild(_ http.ResponseWriter, r *http.Request) (any, error) {
	bd, err := s.build(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if bd.running() {
		bd.hub.publish("log", map[string]any{"at": time.Now(), "text": "stop requested from the console"})
		bd.cancel()
	}
	return bd.status(), nil
}

func hasText(atts []harness.Attachment) bool {
	for _, a := range atts {
		if a.Kind == harness.AttachText {
			return true
		}
	}
	return false
}
