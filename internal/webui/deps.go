package webui

import (
	"context"
	"net/http"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/deps"
)

// The dependency gate: a console given a deps.Manager (UseDeps) installs
// what is missing as it starts, and while a required dependency is
// missing or installing every page shows only the gate (common.js) and the
// server refuses runs and cooks. A console without one (tests) is never
// gated.

// UseDeps gates the console on m and starts installing what fails its
// check in the background; with everything present that is one round of
// checks and no request.
func (s *Server) UseDeps(m *deps.Manager) {
	s.deps, s.depsHub = m, newHub()
	m.OnChange = func(st deps.State) { s.depsHub.publish("deps", st) }
	m.Install(s.ctx)
}

// depsView is GET /api/deps: the state, and the stream's newest event, to
// follow /api/deps/events from.
type depsView struct {
	deps.State
	Managed bool `json:"managed"`
	Seq     int  `json:"seq"`
}

func (s *Server) depsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/deps", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.depsState(r.Context()), nil
	}))
	mux.HandleFunc("POST /api/deps/install", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		if s.deps == nil {
			return nil, failf(http.StatusNotFound, "this console manages no dependencies")
		}
		s.deps.Install(s.ctx)
		return s.depsState(s.ctx), nil
	}))
	mux.HandleFunc("GET /api/deps/events", func(w http.ResponseWriter, r *http.Request) {
		if s.deps == nil {
			http.Error(w, "this console manages no dependencies", http.StatusNotFound)
			return
		}
		s.depsHub.serve(w, r)
	})
}

func (s *Server) depsState(ctx context.Context) depsView {
	if s.deps == nil {
		return depsView{State: deps.State{Deps: []deps.Status{}, Ready: true}}
	}
	// Every page load checks again (milliseconds: file sizes and an
	// already loaded library), so a damaged runtime shows at once.
	// The sequence number is taken first: whatever happens after the
	// check reaches a page that follows the stream from it.
	seq := s.depsHub.last()
	_, st := s.deps.Ready(ctx)
	return depsView{State: st, Managed: true, Seq: seq}
}

// depsGate refuses what needs MaaFramework while the gate is up.
func (s *Server) depsGate(ctx context.Context) error {
	if s.deps == nil {
		return nil
	}
	ok, st := s.deps.Ready(ctx)
	if ok {
		return nil
	}
	msg := "dependencies are being installed: wait for 安装依赖 to finish"
	if !st.Installing {
		msg = "dependencies missing (" + strings.Join(st.Missing(), ", ") + "): install them with 安装依赖 first"
	}
	return &apiError{status: http.StatusServiceUnavailable, msg: msg, extra: map[string]any{"deps": st}}
}

// closeDeps ends the installation and the gate's streams.
func (s *Server) closeDeps() {
	if s.deps == nil {
		return
	}
	if done := s.deps.Running(); done != nil {
		<-done
	}
	s.depsHub.close()
}
