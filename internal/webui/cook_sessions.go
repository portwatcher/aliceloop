package webui

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// What the Cook page's start stage reads besides uploads: the recent cook
// sessions it can continue, the base recipe it derives from, and where a
// recipe name puts the draft.

// maxSessionsListed bounds the 继续 list.
const maxSessionsListed = 40

// sessionRoots are the session roots by the name the page uses: cooks,
// and builds, where `aliceloop build` kept them before the rename.
func (s *Server) sessionRoots() map[string]string {
	return map[string]string{"cooks": s.cooksRoot(), "builds": filepath.Join(s.Home, "builds")}
}

var sessionSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

// sessionView is one session in the 继续 list. Key (root/recipe/id) is
// what the start request's session field names.
type sessionView struct {
	Key       string    `json:"key"`
	Root      string    `json:"root"`
	ID        string    `json:"id"`
	Recipe    string    `json:"recipe"`
	RecipeDir string    `json:"recipe_dir"`
	Status    string    `json:"status"`
	Cap       string    `json:"cap,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Task      string    `json:"task"`
	From      string    `json:"from,omitempty"`
	SpentUSD  float64   `json:"spent_usd"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	// Live is set while the session runs in this console.
	Live bool `json:"live,omitempty"`
}

// sessionHead is the part of session.json the list reads.
type sessionHead struct {
	Version   string        `json:"version"`
	ID        string        `json:"id"`
	Recipe    string        `json:"recipe"`
	RecipeDir string        `json:"recipe_dir"`
	TaskBook  string        `json:"task_book"`
	From      *harness.Base `json:"from"`
	Created   time.Time     `json:"created"`
	Updated   time.Time     `json:"updated"`
	Status    string        `json:"status"`
	Cap       string        `json:"cap"`
	Reason    string        `json:"reason"`
	Counters  struct {
		SpentUSD float64 `json:"spent_usd"`
	} `json:"counters"`
}

// listSessions is GET /api/cooks/sessions: the newest sessions under both
// roots, newest first.
func (s *Server) listSessions(http.ResponseWriter, *http.Request) (any, error) {
	out := []sessionView{}
	for root, dir := range s.sessionRoots() {
		recipes, _ := os.ReadDir(dir)
		for _, rd := range recipes {
			if !rd.IsDir() || !sessionSegment.MatchString(rd.Name()) {
				continue
			}
			ids, _ := os.ReadDir(filepath.Join(dir, rd.Name()))
			for _, id := range ids {
				if !id.IsDir() || !sessionSegment.MatchString(id.Name()) {
					continue
				}
				v, err := readSessionHead(filepath.Join(dir, rd.Name(), id.Name()))
				if err != nil {
					continue
				}
				v.Key, v.Root = root+"/"+rd.Name()+"/"+id.Name(), root
				out = append(out, v)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	if len(out) > maxSessionsListed {
		out = out[:maxSessionsListed]
	}
	s.mu.Lock()
	for i := range out {
		if b := s.builds[out[i].ID]; b != nil && b.running() {
			out[i].Live = true
		}
	}
	s.mu.Unlock()
	return map[string]any{"sessions": out}, nil
}

func readSessionHead(dir string) (sessionView, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		return sessionView{}, err
	}
	var h sessionHead
	if err := json.Unmarshal(raw, &h); err != nil {
		return sessionView{}, err
	}
	if h.Version != harness.SessionVersion && h.Version != harness.LegacySessionVersion {
		return sessionView{}, errors.New("unsupported session version")
	}
	task := strings.TrimSpace(h.TaskBook)
	if r := []rune(task); len(r) > 160 {
		task = string(r[:160]) + "…"
	}
	v := sessionView{ID: h.ID, Recipe: h.Recipe, RecipeDir: h.RecipeDir, Status: h.Status, Cap: h.Cap, Reason: h.Reason, Task: task,
		SpentUSD: h.Counters.SpentUSD, Created: h.Created, Updated: h.Updated}
	if h.From != nil {
		v.From = h.From.Name
	}
	return v, nil
}

// sessionDir resolves a 继续 key (root/recipe/id) to its directory and
// the recipe directory the session writes.
func (s *Server) sessionDir(key string) (string, string, error) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 || !sessionSegment.MatchString(parts[1]) || !sessionSegment.MatchString(parts[2]) {
		return "", "", failf(http.StatusBadRequest, "bad session "+key)
	}
	root, ok := s.sessionRoots()[parts[0]]
	if !ok {
		return "", "", failf(http.StatusBadRequest, "bad session "+key)
	}
	dir := filepath.Join(root, parts[1], parts[2])
	v, err := readSessionHead(dir)
	if err != nil {
		return "", "", failf(http.StatusNotFound, "no cook session "+key)
	}
	return dir, v.RecipeDir, nil
}

// baseView is a base recipe as the start stage previews it.
type baseView struct {
	Name    string      `json:"name"`
	Game    recipe.Game `json:"game"`
	Entries []entryView `json:"entries"`
	Screens []string    `json:"screens"`
	Nodes   int         `json:"nodes"`
}

// describeBase loads a recipe attachment's path: a directory, a .zip or
// an installed name.
func (s *Server) describeBase(path string) (*baseView, error) {
	dir, cleanup, err := recipe.Resolve(path, s.library())
	if err != nil {
		return nil, err
	}
	defer cleanup()
	l, err := recipe.Load(dir)
	if err != nil {
		return nil, err
	}
	v := &baseView{Name: l.Name, Game: l.Game, Entries: []entryView{}, Screens: []string{}, Nodes: len(l.Nodes)}
	for _, e := range l.Entries {
		v.Entries = append(v.Entries, entryView{Name: e.Name, Description: e.Description, Timeout: e.Timeout, Optional: e.Optional})
	}
	for _, sc := range l.Screens {
		v.Screens = append(v.Screens, sc.Name)
	}
	return v, nil
}

// runView is a run attachment as the page shows it: how the run went,
// where it failed as one line (runFailure) and as the failure that ended
// it (Entry "" with a Reason: the start check), for the prefilled task.
type runView struct {
	ID      string `json:"id"`
	Recipe  string `json:"recipe"`
	Started string `json:"started,omitempty"`
	Ended   string `json:"ended,omitempty"`
	Passed  bool   `json:"passed"`
	Failed  string `json:"failed,omitempty"`
	Error   string `json:"error,omitempty"`
	Entries int    `json:"entries"`
	Entry   string `json:"entry,omitempty"`
	Node    string `json:"node,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// describeRun reads a run attachment's record.
func describeRun(dir string) (*runView, error) {
	r, err := harness.ReadRun(dir)
	if err != nil {
		return nil, err
	}
	v := &runView{ID: r.ID, Recipe: r.Recipe, Started: r.Started, Ended: r.Ended, Passed: r.Passed, Failed: runFailure(r), Error: r.Error, Entries: len(r.Entries)}
	if f := r.Stop(); f != nil && !r.Passed {
		v.Entry, v.Node, v.Reason = f.Entry, f.Node, f.Reason
	}
	return v, nil
}

// draftState is GET /api/cooks/draft?name=&derive=: where a recipe name
// puts the draft and what a cook would do there (harness.CheckRecipeDir).
func (s *Server) draftState(_ http.ResponseWriter, r *http.Request) (any, error) {
	name := r.URL.Query().Get("name")
	if !draftName.MatchString(name) {
		return nil, failf(http.StatusBadRequest, "a recipe name is letters, digits and _ . - (at most 64)")
	}
	dir := filepath.Join(s.Home, "drafts", name)
	state, err := harness.CheckRecipeDir(dir, r.URL.Query().Get("derive") == "1")
	out := map[string]any{"name": name, "dir": dir, "state": state}
	if err != nil {
		out["state"], out["error"] = "refused", err.Error()
	}
	return out, nil
}
