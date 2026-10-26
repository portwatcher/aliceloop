package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/transport"
	"gopkg.in/yaml.v3"
)

// compileJob is one natural-language compilation driven from the console.
// The planner's questions reach the page as "question" events and come back
// through /api/answer; the result waits in the job until the page fetches it.
type compileJob struct {
	running bool
	broker  *clarify.Broker
	cancel  context.CancelFunc
	done    chan struct{}
	recipe  string
	name    string
	plan    []recipe.PlanStatus
	// assumptions are what the planner filled in instead of asking.
	assumptions []planner.Assumption
	err         string
}

func (s *Server) compile(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.compileStatus(w)
		return
	}
	if s.ReadOnly {
		http.Error(w, "CLI run is active", 409)
		return
	}
	if !method(w, r, "POST") {
		return
	}
	var in struct {
		Prompt  string `json:"prompt"`
		UseBase bool   `json:"use_base"`
		// Attach is a directory on this host whose manifest.json lists
		// per-game attachments; the planner sees the manifest only.
		Attach string `json:"attach"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); e != nil || in.Prompt == "" {
		http.Error(w, "compile needs a JSON body with a prompt", 400)
		return
	}
	p := loop.NewPlanner(s.Config)
	if p == nil {
		http.Error(w, "configure ALICELOOP_API_KEY or ALICELOOP_BASE_URL to compile tasks", 400)
		return
	}
	// The manifest is read before taking the server lock.
	var attachments *planner.Attachments
	if in.Attach != "" {
		dir, err := filepath.Abs(in.Attach)
		if err == nil {
			attachments, err = planner.LoadAttachments(dir)
		}
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job != nil && s.job.running {
		http.Error(w, "compilation already active", 409)
		return
	}
	var base *recipe.Recipe
	if in.UseBase {
		if s.recipe == nil {
			http.Error(w, "load a recipe to adapt first", 400)
			return
		}
		base = s.recipe
	}
	ctx, cancel := context.WithCancel(s.ctx)
	job := &compileJob{running: true, cancel: cancel, done: make(chan struct{})}
	job.broker = &clarify.Broker{OnRequest: func(req clarify.Request) {
		message := fmt.Sprintf("Clarification round %d", req.Round)
		if req.Reason != "" {
			message += ": " + req.Reason
		}
		s.Events.Publish(loop.Event{Time: time.Now(), Kind: "question", Message: message, Clarify: &req})
	}}
	s.job = job
	go s.runCompile(ctx, job, p, in.Prompt, planner.CompileOptions{BaseRecipe: base, Clarifier: job.broker, Attachments: attachments})
	respond(w, 202, map[string]bool{"compiling": true})
}

// runCompile references attachments by absolute path: a recipe compiled here
// has no file location until the user saves it.
func (s *Server) runCompile(ctx context.Context, job *compileJob, p *planner.Planner, prompt string, options planner.CompileOptions) {
	defer close(job.done)
	var usage transport.UsageTotal
	p.OnUsage = usage.Add
	result, err := p.CompileTask(ctx, prompt, options)
	s.mu.Lock()
	job.running, job.cancel = false, nil
	var message string
	if err != nil {
		job.err = err.Error()
		message = "Compile failed: " + job.err
	} else if b, e := yaml.Marshal(result.Recipe); e != nil {
		job.err = e.Error()
		message = "Compile failed: " + job.err
	} else {
		compiled := result.Recipe
		job.recipe, job.name, job.plan, job.assumptions = string(b), compiled.Name, compiled.TrackPlan(0, 0, false), result.Assumptions
		message = fmt.Sprintf("Compiled %s with %d macro tasks and %d assumptions", compiled.Name, len(job.plan), len(job.assumptions))
	}
	if usage.Requests > 0 {
		message += "; planner usage: " + usage.String()
	}
	plan := job.plan
	s.mu.Unlock()
	s.Events.Publish(loop.Event{Time: time.Now(), Kind: "compiled", Message: message, Plan: plan})
}

func (s *Server) compileStatus(w http.ResponseWriter) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	job := s.job
	if job == nil {
		respond(w, 200, map[string]any{"running": false})
		return
	}
	respond(w, 200, map[string]any{"running": job.running, "question": job.broker.Pending(), "recipe": job.recipe, "name": job.name, "plan": job.plan, "assumptions": job.assumptions, "error": job.err})
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	if s.ReadOnly {
		http.Error(w, "CLI run is active", 409)
		return
	}
	if !method(w, r, "POST") {
		return
	}
	var in struct {
		Round   int              `json:"round"`
		Answers []clarify.Answer `json:"answers"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); e != nil {
		http.Error(w, "invalid answers", 400)
		return
	}
	s.mu.RLock()
	job := s.job
	s.mu.RUnlock()
	if job == nil {
		http.Error(w, "no compilation is waiting for answers", 409)
		return
	}
	if e := job.broker.Submit(in.Round, in.Answers); e != nil {
		http.Error(w, e.Error(), 409)
		return
	}
	respond(w, 200, map[string]bool{"accepted": true})
}

func (s *Server) cancelCompile(w http.ResponseWriter, r *http.Request) {
	if !method(w, r, "POST") {
		return
	}
	s.mu.RLock()
	var cancel context.CancelFunc
	if s.job != nil && s.job.running {
		cancel = s.job.cancel
	}
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	respond(w, 200, map[string]bool{"stopping": cancel != nil})
}
