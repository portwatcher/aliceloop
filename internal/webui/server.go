package webui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/portwatcher/aliceloop/pkg/actor"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"gopkg.in/yaml.v3"
)

//go:embed static/*
var assets embed.FS

type Server struct {
	ReadOnly      bool
	KeepConnected bool
	Config        config.Config
	Events        *actor.Bus[loop.Event]
	mu            sync.RWMutex
	recipe        *recipe.Recipe
	frame         []byte
	latest        loop.Event
	running       bool
	cancel        context.CancelFunc
	done          chan struct{}
	ctx           context.Context
	stop          context.CancelFunc
	observerDone  chan struct{}
	connection    *consoleConnection
	plan          []recipe.PlanStatus
	job           *compileJob
}

func New(ctx context.Context, c config.Config) *Server {
	ctx, cancel := context.WithCancel(ctx)
	s := &Server{Config: c, Events: actor.NewBus[loop.Event](), ctx: ctx, stop: cancel, observerDone: make(chan struct{})}
	events, unsub := s.Events.Subscribe(64)
	go func() {
		defer close(s.observerDone)
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-events:
				if !ok {
					return
				}
				s.mu.Lock()
				if e.State != nil {
					s.latest = e
				}
				if len(e.Frame) > 0 {
					s.frame = append([]byte(nil), e.Frame...)
				}
				if len(e.Plan) > 0 {
					s.plan = e.Plan
				}
				s.mu.Unlock()
			}
		}
	}()
	return s
}
func (s *Server) Close() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	done := s.done
	job := s.job
	s.mu.Unlock()
	if done != nil {
		<-done
	}
	if s.connection != nil {
		_ = s.connection.disconnect()
	}
	s.stop()
	if job != nil {
		<-job.done
	}
	<-s.observerDone
	s.Events.Close()
}
func (s *Server) PublishLog(text string) {
	s.Events.Publish(loop.Event{Time: time.Now(), Kind: "log", Message: text})
}
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("/", http.FileServer(http.FS(static)))
	mux.HandleFunc("/api/example", s.example)
	mux.HandleFunc("/api/recipe", s.load)
	mux.HandleFunc("/api/run", s.run)
	mux.HandleFunc("/api/stop", s.halt)
	mux.HandleFunc("/api/status", s.status)
	mux.HandleFunc("/api/compile", s.compile)
	mux.HandleFunc("/api/compile/cancel", s.cancelCompile)
	mux.HandleFunc("/api/answer", s.answer)
	mux.HandleFunc("/frame.png", s.screen)
	mux.HandleFunc("/ws", s.websocket)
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
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
func method(w http.ResponseWriter, r *http.Request, m string) bool {
	if r.Method != m {
		w.Header().Set("Allow", m)
		http.Error(w, "method not allowed", 405)
		return false
	}
	return true
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func (s *Server) example(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "GET") {
		return
	}
	b, _ := yaml.Marshal(loop.DemoRecipe())
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
}
func (s *Server) load(w http.ResponseWriter, r *http.Request) {
	if s.ReadOnly {
		http.Error(w, "CLI run is active", 409)
		return
	}
	if !method(w, r, "POST") {
		return
	}
	b, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if e != nil {
		http.Error(w, "recipe exceeds 2MB", 413)
		return
	}
	rec, e := recipe.Parse(b)
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		http.Error(w, "stop the current run before loading a recipe", 409)
		return
	}
	s.recipe = rec
	s.plan = rec.TrackPlan(0, 0, false)
	respond(w, 200, map[string]any{"name": rec.Name, "waypoints": len(rec.Navigation.Waypoints), "tasks": len(rec.Tasks), "driver": rec.Target.Driver, "plan": s.plan})
}
func (s *Server) run(w http.ResponseWriter, r *http.Request) {
	if s.ReadOnly {
		http.Error(w, "CLI run is active", 409)
		return
	}
	if !method(w, r, "POST") {
		return
	}
	var in struct {
		MaxTicks   int  `json:"max_ticks"`
		NoRecovery bool `json:"no_recovery"`
	}
	if r.ContentLength != 0 {
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); e != nil {
			http.Error(w, "invalid run settings", 400)
			return
		}
	}
	if in.MaxTicks < 0 {
		http.Error(w, "max_ticks cannot be negative", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		http.Error(w, "run already active", 409)
		return
	}
	if s.recipe == nil {
		http.Error(w, "load a recipe first", 400)
		return
	}
	d, e := s.driverForRun()
	if e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	s.running = true
	engine := &loop.Engine{Recipe: s.recipe, Driver: d, Decider: loop.NewDecider(s.Config, func(e error) { s.PublishLog("tactical fallback: " + e.Error()) }), Planner: loop.NewPlanner(s.Config), NoRecovery: in.NoRecovery, Bus: s.Events, MaxTicks: in.MaxTicks, Realtime: true}
	go func(done chan struct{}) {
		defer close(done)
		var result loop.Result
		e := actor.Supervise(ctx, actor.Func(func(ctx context.Context) error { var err error; result, err = engine.Run(ctx); return err }))
		cancel()
		s.mu.Lock()
		s.running = false
		s.cancel = nil
		s.mu.Unlock()
		if e != nil {
			s.PublishLog(e.Error())
		}
		message := fmt.Sprintf("run complete=%t, ticks=%d", result.Completed, result.Ticks)
		if e != nil {
			message = "Run stopped: " + e.Error()
		}
		s.Events.Publish(loop.Event{Time: time.Now(), Kind: "status", Message: message})
	}(s.done)
	respond(w, 202, map[string]bool{"running": true})
}
func (s *Server) halt(w http.ResponseWriter, r *http.Request) {
	if s.ReadOnly {
		http.Error(w, "stop the CLI run with Ctrl+C", 409)
		return
	}
	if !method(w, r, "POST") {
		return
	}
	s.mu.RLock()
	cancel := s.cancel
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	respond(w, 200, map[string]bool{"stopping": cancel != nil})
}
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "GET") {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	respond(w, 200, map[string]any{"running": s.running || s.ReadOnly, "read_only": s.ReadOnly, "latest": s.latest, "plan": s.plan})
}
func (s *Server) screen(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "GET") {
		return
	}
	s.mu.RLock()
	frame := s.frame
	s.mu.RUnlock()
	if len(frame) == 0 {
		http.Error(w, "no frame yet", 404)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(frame)
}
func (s *Server) websocket(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "" || strings.TrimSuffix(origin, "/") == "http://"+r.Host
	}}
	conn, e := up.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	conn.SetReadLimit(1024)
	go func() {
		defer cancel()
		for {
			if _, _, e := conn.ReadMessage(); e != nil {
				return
			}
		}
	}()
	events, unsub := s.Events.Subscribe(32)
	defer unsub()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if e = conn.WriteMessage(websocket.PingMessage, nil); e != nil {
				return
			}
		case event, ok := <-events:
			if !ok {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if e = conn.WriteJSON(event); e != nil {
				return
			}
		}
	}
}
