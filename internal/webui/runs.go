package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
)

// RunRequest is a run as the console starts it: the recipe directory, the
// game's executable ("-" for an Android recipe), the entries to run
// instead of the manifest's (none for the manifest) and the blocker policy.
type RunRequest struct {
	Dir           string
	Game          string
	Entries       []maaext.Entry
	StopOnBlocker bool
	ADB           string
}

// RunHooks connect a run to its console stream: progress lines, blocker
// notices, and the evidence directory once it is open.
type RunHooks struct {
	Log    func(format string, args ...any)
	Notify resolver.Notifier
	Opened func(dir string)
}

// RunFunc runs a recipe to its end or until ctx is cancelled (Stop). The
// real one is runrecipe.Prepare and Prepared.Run, the CLI's code path.
type RunFunc func(ctx context.Context, req RunRequest, h RunHooks) (runrecipe.Record, error)

// PreflightFunc checks a run's prerequisites before startRun remembers the
// game's path and starts it; the real one is runrecipe.Preflight, which
// Prepare runs again.
type PreflightFunc func(ctx context.Context, req RunRequest, l *recipe.Loaded) error

func (s *Server) realPreflight(ctx context.Context, req RunRequest, l *recipe.Loaded) error {
	return runrecipe.Preflight(ctx, runrecipe.Options{Game: req.Game, Serial: req.ADB}, l, s.Config)
}

func (s *Server) realRun(ctx context.Context, req RunRequest, h RunHooks) (runrecipe.Record, error) {
	p, err := runrecipe.Prepare(ctx, runrecipe.Options{Game: req.Game, Recipe: req.Dir, Entries: req.Entries, Serial: req.ADB,
		StopOnBlocker: req.StopOnBlocker, Root: s.runsRoot(), Library: s.library(), Games: s.games(), Log: h.Log, Notify: h.Notify}, s.Config)
	if err != nil {
		return runrecipe.Record{}, err
	}
	defer p.Close()
	return p.Run(ctx, func(seq *evidence.Run) { h.Opened(seq.Dir) })
}

// Run states.
const (
	statePreparing = "preparing"
	stateRunning   = "running"
	stateStopping  = "stopping"
	statePassed    = "passed"
	stateFailed    = "failed"
	stateStopped   = "stopped"
)

// runStatus is GET /api/runs/{id}.
type runStatus struct {
	ID            string             `json:"id"`
	Recipe        string             `json:"recipe"`
	RecipeName    string             `json:"recipe_name"`
	State         string             `json:"state"`
	Started       time.Time          `json:"started"`
	Ended         *time.Time         `json:"ended,omitempty"`
	Dir           string             `json:"dir,omitempty"`
	StopOnBlocker bool               `json:"stop_on_blocker"`
	Entries       []entryState       `json:"entries"`
	Screen        string             `json:"screen,omitempty"`
	Frame         *frameView         `json:"frame,omitempty"`
	Blocker       *blockerView       `json:"blocker,omitempty"`
	Error         string             `json:"error,omitempty"`
	Report        *maaext.PlanReport `json:"report,omitempty"`
}

// entryState is a manifest entry (or a development entry) with its passes.
type entryState struct {
	Index    int         `json:"index"`
	Name     string      `json:"name"`
	Optional bool        `json:"optional,omitempty"`
	State    string      `json:"state"`
	Passes   []entryPass `json:"passes"`
}

// blockerView is the newest blocker: waiting while the pause resolver
// watches for the screen to change.
type blockerView struct {
	Kind    string    `json:"kind"`
	Node    string    `json:"node"`
	Screen  string    `json:"screen,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Message string    `json:"message,omitempty"`
	Waiting bool      `json:"waiting"`
	At      time.Time `json:"at"`
}

// run is one console run.
type run struct {
	hub    *hub
	cancel context.CancelFunc
	mu     sync.Mutex
	st     runStatus
	frames []frameView
}

func (r *run) status() runStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.st
	st.Entries = append([]entryState(nil), r.st.Entries...)
	for i := range st.Entries {
		st.Entries[i].Passes = append([]entryPass(nil), st.Entries[i].Passes...)
	}
	// The pointers are copied too: finish clears Blocker.Waiting under the
	// lock while an earlier copy may still be on its way to a JSON encoder.
	if r.st.Blocker != nil {
		b := *r.st.Blocker
		st.Blocker = &b
	}
	if r.st.Report != nil {
		rp := *r.st.Report
		st.Report = &rp
	}
	return st
}

func (r *run) done() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st.Ended != nil
}

// update changes the status and publishes it.
func (r *run) update(f func(*runStatus)) {
	r.mu.Lock()
	f(&r.st)
	r.mu.Unlock()
	r.hub.publish("status", r.status())
}

func (s *Server) runRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/runs", handle(s.startRun))
	mux.HandleFunc("GET /api/runs", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []runStatus{}
		for _, r := range s.runs {
			out = append(out, r.status())
		}
		active := ""
		if s.active != nil && !s.active.done() {
			active = s.active.status().ID
		}
		return map[string]any{"runs": out, "active": active}, nil
	}))
	mux.HandleFunc("GET /api/runs/{id}", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		rn, err := s.run(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return rn.status(), nil
	}))
	mux.HandleFunc("GET /api/runs/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		rn, err := s.run(r.PathValue("id"))
		if err != nil {
			handle(func(http.ResponseWriter, *http.Request) (any, error) { return nil, err })(w, r)
			return
		}
		rn.hub.serve(w, r)
	})
	mux.HandleFunc("GET /api/runs/{id}/frames/{file}", s.runFrame)
	mux.HandleFunc("POST /api/runs/{id}/stop", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		rn, err := s.run(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if !rn.done() {
			rn.update(func(st *runStatus) { st.State = stateStopping })
			rn.cancel()
		}
		return rn.status(), nil
	}))
}

func (s *Server) run(id string) (*run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[id]; r != nil {
		return r, nil
	}
	return nil, failf(http.StatusNotFound, "no run "+id+" in this console")
}

// runningRecipe is the recipe reference of the active run, or "".
func (s *Server) runningRecipe() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.done() {
		return ""
	}
	return s.active.status().Recipe
}

type startRunRequest struct {
	Recipe        string   `json:"recipe"`
	Game          string   `json:"game"`
	Entries       []string `json:"entries"`
	StopOnBlocker *bool    `json:"stop_on_blocker"`
	ADB           string   `json:"adb"`
}

// startRun checks the request, refuses a second run, and starts the run
// in the background; the reply is its status.
func (s *Server) startRun(w http.ResponseWriter, r *http.Request) (any, error) {
	var req startRunRequest
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	if err := s.depsGate(r.Context()); err != nil {
		return nil, err
	}
	dir, _, err := s.recipeDir(req.Recipe)
	if err != nil {
		return nil, err
	}
	l, err := recipe.Load(dir)
	if err != nil {
		return nil, failf(http.StatusBadRequest, "recipe: "+err.Error())
	}
	rr := RunRequest{Dir: dir, Game: "-", StopOnBlocker: req.StopOnBlocker == nil || *req.StopOnBlocker, ADB: strings.TrimSpace(req.ADB)}
	if l.Game.Platform == recipe.PlatformAndroid {
		if rr.ADB == "" {
			return nil, failf(http.StatusBadRequest, "this recipe targets android: give the device serial")
		}
	} else if req.Game != "" {
		if rr.Game, err = checkGamePath(req.Game); err != nil {
			return nil, err
		}
	} else if path, _ := s.games().Remembered(l.Game.ID); path == "" {
		return nil, failf(http.StatusBadRequest, fmt.Sprintf("no executable remembered for %s: give the game's path once", l.Game.ID))
	}
	st := runStatus{Recipe: req.Recipe, RecipeName: l.Name, State: statePreparing, Started: time.Now(), StopOnBlocker: rr.StopOnBlocker, Entries: []entryState{}}
	if len(req.Entries) > 0 {
		for i, name := range req.Entries {
			rr.Entries = append(rr.Entries, maaext.Entry{Name: name})
			st.Entries = append(st.Entries, entryState{Index: i, Name: name, State: "pending", Passes: []entryPass{}})
		}
		if _, err := runrecipe.CheckEntries(l, append([]maaext.Entry(nil), rr.Entries...), time.Minute); err != nil {
			return nil, failf(http.StatusBadRequest, err.Error())
		}
	} else {
		for i, e := range l.Entries {
			st.Entries = append(st.Entries, entryState{Index: i, Name: e.Name, Optional: e.Optional, State: "pending", Passes: []entryPass{}})
		}
	}
	// The CLI's checks, before the path is remembered: a run that cannot
	// start never touches the game.
	if s.Preflight != nil {
		if err := s.Preflight(r.Context(), rr, l); err != nil {
			return nil, failf(http.StatusBadRequest, err.Error())
		}
	}
	if rr.Game != "-" {
		if err := s.games().Remember(l.Game.ID, rr.Game); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	if s.active != nil && !s.active.done() {
		id := s.active.status().ID
		s.mu.Unlock()
		return nil, &apiError{status: http.StatusConflict, msg: "a run is in progress: one run at a time", extra: map[string]any{"running": id}}
	}
	if b := s.liveBuild(); b != "" {
		s.mu.Unlock()
		return nil, &apiError{status: http.StatusConflict, msg: "a build is driving a game; stop it before a run", extra: map[string]any{"build": b}}
	}
	ctx, cancel := context.WithCancel(s.ctx)
	st.ID = evidence.NewRunID(time.Now())
	rn := &run{hub: newHub(), cancel: cancel, st: st}
	s.runs[st.ID], s.active = rn, rn
	s.wg.Add(1)
	s.mu.Unlock()
	initial := rn.status()
	rn.hub.publish("status", initial)
	go func() {
		defer s.wg.Done()
		s.execute(ctx, rn, rr)
	}()
	return initial, nil
}

// execute runs rr, tails its evidence into the stream and records the end.
func (s *Server) execute(ctx context.Context, rn *run, rr RunRequest) {
	defer rn.cancel()
	var tail *tailer
	tailDone := make(chan struct{})
	opened := make(chan string, 1)
	go func() {
		defer close(tailDone)
		var dir string
		select {
		case dir = <-opened:
		case <-ctx.Done():
			return
		}
		tail = newTailer(dir, rn.tailed, rn.addFrame, rn.setScreen)
		tick := time.NewTicker(tailPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				tail.poll()
			}
		}
	}()
	hooks := RunHooks{
		Log: func(f string, a ...any) {
			rn.hub.publish("log", map[string]any{"at": time.Now(), "text": fmt.Sprintf(f, a...)})
		},
		Notify: resolver.NotifierFunc(func(_ context.Context, n resolver.Notice) error {
			rn.notice(n)
			return nil
		}),
		Opened: func(dir string) {
			rn.update(func(st *runStatus) { st.Dir, st.State = dir, stateRunning })
			opened <- dir
		},
	}
	rec, err := s.RunFunc(ctx, rr, hooks)
	rn.cancel()
	<-tailDone
	if tail != nil {
		tail.poll()
	}
	rn.finish(rec, err, ctx)
	rn.hub.close()
}

// finish records the outcome: per-entry outcomes from the report, the
// state, and the error.
func (r *run) finish(rec runrecipe.Record, err error, ctx context.Context) {
	r.update(func(st *runStatus) {
		now := time.Now()
		st.Ended = &now
		if rec.Entries != nil || rec.Start != nil {
			report := rec.PlanReport
			st.Report = &report
			for i := range st.Entries {
				st.Entries[i].Passes = []entryPass{}
				st.Entries[i].State = "not run"
			}
			for _, o := range rec.Entries {
				if o.Index < 0 || o.Index >= len(st.Entries) {
					continue
				}
				e := &st.Entries[o.Index]
				e.Passes = append(e.Passes, entryPass{Index: o.Index, Name: o.Name, Pass: o.Pass, State: o.Outcome, Error: o.Error})
				e.State = o.Outcome
			}
		}
		stopped := st.State == stateStopping || errors.Is(err, context.Canceled)
		switch {
		case stopped:
			st.State = stateStopped
		case err == nil && rec.Passed:
			st.State = statePassed
		default:
			st.State = stateFailed
		}
		msg := rec.Error
		if err != nil {
			msg = strings.TrimSpace(err.Error() + "\n" + msg)
		}
		if stopped && msg == "" {
			msg = "stopped from the console"
		}
		st.Error = msg
		if st.Blocker != nil {
			st.Blocker.Waiting = false
		}
	})
}

// tailed publishes what the tailer read; an entry pass also updates the
// entry list.
func (r *run) tailed(typ string, data any) {
	if p, ok := data.(entryPass); ok && typ == "entry" {
		r.mu.Lock()
		if p.Index >= 0 && p.Index < len(r.st.Entries) {
			e := &r.st.Entries[p.Index]
			if n := len(e.Passes); n > 0 && e.Passes[n-1].Pass == p.Pass {
				e.Passes[n-1] = p
			} else {
				e.Passes = append(e.Passes, p)
			}
			e.State = p.State
		}
		r.mu.Unlock()
	}
	r.hub.publish(typ, data)
}

func (r *run) addFrame(f frameView) int {
	r.mu.Lock()
	f.N = len(r.frames) + 1
	r.frames = append(r.frames, f)
	if f.Screen != "" {
		r.st.Screen = f.Screen
	}
	r.st.Frame = &f
	r.mu.Unlock()
	r.hub.publish("frame", f)
	return f.N
}

func (r *run) setScreen(screen string) {
	r.mu.Lock()
	r.st.Screen = screen
	r.mu.Unlock()
}

// notice is a pause resolver's notice: a blocker waiting for the screen
// to change, or the change that resumed it.
func (r *run) notice(n resolver.Notice) {
	b := blockerView{Kind: n.Blocker.Kind, Node: n.Blocker.Node, Screen: n.Blocker.Screen, Reason: n.Blocker.Reason, Message: n.Message, Waiting: !n.Resumed, At: time.Now()}
	r.update(func(st *runStatus) { st.Blocker = &b })
	r.hub.publish("notice", b)
}

// runFrame serves frames/<n>.png of a run.
func (s *Server) runFrame(w http.ResponseWriter, r *http.Request) {
	rn, err := s.run(r.PathValue("id"))
	n, convErr := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), ".png"))
	if err == nil && (convErr != nil || !strings.HasSuffix(r.PathValue("file"), ".png")) {
		err = failf(http.StatusBadRequest, "frames are <n>.png")
	}
	var path string
	if err == nil {
		rn.mu.Lock()
		if n >= 1 && n <= len(rn.frames) {
			path = rn.frames[n-1].path
		}
		rn.mu.Unlock()
		if path == "" {
			err = failf(http.StatusNotFound, "no frame "+strconv.Itoa(n))
		}
	}
	if err != nil {
		handle(func(http.ResponseWriter, *http.Request) (any, error) { return nil, err })(w, r)
		return
	}
	servePNG(w, r, path)
}

// servePNG serves a PNG from the evidence; frames never change.
func servePNG(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "frame not found", http.StatusNotFound)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.Error(w, "frame not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}
