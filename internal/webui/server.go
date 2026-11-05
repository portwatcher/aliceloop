// Package webui serves the local console: the Run, Library, Cook, Map and
// Settings pages and their JSON API, and the update banner. Every route sits behind the loopback
// and same-origin rules, so a DNS-rebinding page or another site cannot
// drive the game.
// Runs and cooks start in-process through the same code as the CLI
// (pkg/runrecipe, pkg/harness), and their events stream to the page as
// server-sent events.
package webui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

//go:embed static/*
var assets embed.FS

// Server is one console process. Home is ~/.aliceloop (the library,
// games.json, runs, cooks and config.yaml); Examples is the directory
// whose subdirectories are offered as example recipes. Config is the
// startup configuration runs use; cooks and the Settings page re-read
// Home's config.yaml and the environment each time (LoadConfig, when set,
// replaces that). Preflight, RunFunc and CookSetup check and start the
// real thing; tests replace them.
type Server struct {
	Config     config.Config
	Home       string
	Examples   string
	LoadConfig func() (config.Config, config.Sources, error)
	Preflight  PreflightFunc
	RunFunc    RunFunc
	CookSetup  CookSetup

	ctx  context.Context
	stop context.CancelFunc

	settingsMu sync.Mutex
	// tested is each profile's last connection test (settings_profiles.go).
	testedMu sync.Mutex
	tested   map[string]profileTest
	// agentStatus caches the coding agents' detection (settings.go).
	agentMu     sync.Mutex
	agentStatus map[string]agentStatus

	mu      sync.Mutex
	scratch string
	runs    map[string]*run
	active  *run
	builds  map[string]*build
	wg      sync.WaitGroup

	// stages counts what each upload stage holds (cook_uploads.go).
	stageMu sync.Mutex
	stages  map[string]stageUsage
	// native is the desktop window's side (desktop.go).
	native nativeBridge
	// deps gates the console until its dependencies are installed
	// (deps.go); nil: never gated.
	deps    *deps.Manager
	depsHub *hub
	// upd checks for and installs updates (update.go); nil: never.
	upd *updates
}

func New(ctx context.Context, c config.Config) *Server {
	ctx, cancel := context.WithCancel(ctx)
	s := &Server{Config: c, Home: config.HomeDir(), Examples: "examples", ctx: ctx, stop: cancel,
		runs: map[string]*run{}, builds: map[string]*build{}, stages: map[string]stageUsage{}}
	s.Preflight = s.realPreflight
	s.RunFunc = s.realRun
	s.CookSetup = s.realCook
	return s
}

// Close stops the runs and cooks, waits for them to end and removes the
// dry runs' directories.
func (s *Server) Close() {
	s.stop()
	s.wg.Wait()
	s.closeDeps()
	s.closeUpdates()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scratch != "" {
		os.RemoveAll(s.scratch)
		s.scratch = ""
	}
}

// dryRunDir is a new directory for a dry run's recipe and session. It
// lives as long as the console, so a finished dry run stays viewable.
func (s *Server) dryRunDir() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.scratch == "" {
		d, err := os.MkdirTemp("", "aliceloop-console-")
		if err != nil {
			return "", err
		}
		s.scratch = d
	}
	return os.MkdirTemp(s.scratch, "dry-run-")
}

func (s *Server) library() recipe.Library {
	return recipe.Library{Root: filepath.Join(s.Home, "recipes")}
}

func (s *Server) games() launch.Games {
	return launch.Games{Path: filepath.Join(s.Home, "games.json")}
}

func (s *Server) runsRoot() string  { return filepath.Join(s.Home, "runs") }
func (s *Server) cooksRoot() string { return filepath.Join(s.Home, "cooks") }

// Handler serves the console. Requests must name a loopback host, so a DNS
// rebinding page cannot reach it, and a browser-sent Origin must be this
// console's own.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	// The Build page became the Cook page.
	mux.Handle("GET /build.html", http.RedirectHandler("/cook.html", http.StatusMovedPermanently))
	s.recipeRoutes(mux)
	s.runRoutes(mux)
	s.buildRoutes(mux)
	s.uploadRoutes(mux)
	s.desktopRoutes(mux)
	s.settingsRoutes(mux)
	s.depsRoutes(mux)
	s.updateRoutes(mux)
	s.mapRoutes(mux)
	s.mapLiveRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, e := net.SplitHostPort(host); e == nil {
			host = h
		}
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "loopback host required", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, e := url.Parse(origin)
			if e != nil || u.Host != r.Host || u.Scheme != "http" {
				http.Error(w, "same-origin request required", http.StatusForbidden)
				return
			}
		} else if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "same-origin request required", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		mux.ServeHTTP(w, r)
	})
}

// apiError is an error with its HTTP status and optional fields.
type apiError struct {
	status int
	msg    string
	extra  map[string]any
}

func (e *apiError) Error() string { return e.msg }

func failf(status int, msg string) error { return &apiError{status: status, msg: msg} }

// handle adapts a handler that returns a JSON value or an error.
func handle(f func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v, err := f(w, r)
		if err != nil {
			status, body := http.StatusInternalServerError, map[string]any{"error": err.Error()}
			var ae *apiError
			if errors.As(err, &ae) {
				status = ae.status
				for k, x := range ae.extra {
					body[k] = x
				}
			}
			writeJSON(w, status, body)
			return
		}
		if v != nil {
			writeJSON(w, http.StatusOK, v)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// readJSON decodes a small JSON body strictly.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return failf(http.StatusBadRequest, "request body: "+err.Error())
	}
	return nil
}
