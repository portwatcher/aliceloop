package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// examplePrefix marks a recipe reference as one of the examples, so an
// example and an installed recipe of the same name stay apart.
const examplePrefix = "example:"

// maxImportBytes bounds an uploaded recipe archive.
const maxImportBytes = 512 << 20

// recipeView is one recipe as the pages list it.
type recipeView struct {
	Ref         string      `json:"ref"`
	Name        string      `json:"name"`
	Source      string      `json:"source"`
	Dir         string      `json:"dir"`
	Game        recipe.Game `json:"game"`
	ClientSize  []int       `json:"client_size,omitempty"`
	Entries     []entryView `json:"entries"`
	Screens     int         `json:"screens"`
	Nodes       int         `json:"nodes"`
	InstalledAt string      `json:"installed_at,omitempty"`
	Error       string      `json:"error,omitempty"`
	LastRun     *lastRun    `json:"last_run,omitempty"`
}

type entryView struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Timeout     string `json:"timeout,omitempty"`
	Optional    bool   `json:"optional,omitempty"`
}

// lastRun is the newest run.json under the evidence root for a recipe:
// Dir is its evidence directory (what 修订 attaches to a cook), Failed
// one line on where it failed (runFailure), empty when it passed.
type lastRun struct {
	ID      string `json:"id"`
	Dir     string `json:"dir"`
	Started string `json:"started,omitempty"`
	Ended   string `json:"ended,omitempty"`
	Passed  bool   `json:"passed"`
	Error   string `json:"error,omitempty"`
	Failed  string `json:"failed,omitempty"`
}

func (s *Server) recipeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/recipes", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		list, err := s.recipes()
		return map[string]any{"recipes": list}, err
	}))
	mux.HandleFunc("POST /api/recipes/import", handle(s.importRecipe))
	mux.HandleFunc("GET /api/recipes/{ref}/export", s.exportRecipe)
	mux.HandleFunc("DELETE /api/recipes/{ref}", handle(s.removeRecipe))
	mux.HandleFunc("GET /api/games", handle(s.listGames))
	mux.HandleFunc("PUT /api/games", handle(s.putGame))
}

// recipes lists the installed recipes, then the examples.
func (s *Server) recipes() ([]recipeView, error) {
	installed, err := s.library().List()
	if err != nil {
		return nil, err
	}
	out := []recipeView{}
	for _, in := range installed {
		v := view(in.Name, "installed", in.Dir, in.Recipe, in.Err)
		v.InstalledAt = in.InstalledAt.Format(time.RFC3339)
		out = append(out, s.withLastRun(v))
	}
	for _, dir := range s.exampleDirs() {
		l, err := recipe.Load(dir)
		out = append(out, s.withLastRun(view(examplePrefix+filepath.Base(dir), "example", dir, l, err)))
	}
	return out, nil
}

// exampleDirs are the subdirectories of Examples holding a recipe.json.
func (s *Server) exampleDirs() []string {
	entries, err := os.ReadDir(s.Examples)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		dir := filepath.Join(s.Examples, e.Name())
		if _, err := os.Stat(filepath.Join(dir, recipe.ManifestFile)); e.IsDir() && err == nil {
			if abs, err := filepath.Abs(dir); err == nil {
				dir = abs
			}
			out = append(out, dir)
		}
	}
	return out
}

func view(ref, source, dir string, l *recipe.Loaded, err error) recipeView {
	v := recipeView{Ref: ref, Name: strings.TrimPrefix(ref, examplePrefix), Source: source, Dir: dir, Entries: []entryView{}}
	if err != nil {
		v.Error = err.Error()
		return v
	}
	v.Name, v.Game, v.ClientSize, v.Screens, v.Nodes = l.Name, l.Game, l.ClientSize, len(l.Screens), len(l.Nodes)
	for _, e := range l.Entries {
		v.Entries = append(v.Entries, entryView{Name: e.Name, Description: e.Description, Timeout: e.Timeout, Optional: e.Optional})
	}
	return v
}

func (s *Server) withLastRun(v recipeView) recipeView {
	if v.Error == "" {
		v.LastRun = s.lastRun(v.Name)
	}
	return v
}

// lastRun reads the newest run.json of a recipe's evidence, if any.
func (s *Server) lastRun(name string) *lastRun {
	root := filepath.Join(s.runsRoot(), name)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(root, e.Name(), "run.json"))
		if err != nil {
			continue
		}
		var rec struct {
			Started, Ended, Error string
			Passed                bool
		}
		if json.Unmarshal(raw, &rec) != nil {
			continue
		}
		dir := filepath.Join(root, e.Name())
		last := &lastRun{ID: e.Name(), Dir: dir, Started: rec.Started, Ended: rec.Ended, Passed: rec.Passed, Error: rec.Error}
		// A run.json older than the recipe runner's record has no entries
		// to name the failure from.
		if !rec.Passed {
			if r, err := harness.ReadRun(dir); err == nil {
				last.Failed = runFailure(r)
			}
		}
		return last
	}
	return nil
}

// runFailure is where a run failed, for the page: "<entry> 第 <pass> 遍 ·
// 节点 <node>：<reason>", or "" when it passed or names no failure.
func runFailure(r harness.ImportedRun) string {
	f := r.Stop()
	switch {
	case r.Passed || f == nil:
		return ""
	case f.Entry == "":
		return "起始画面检查：" + f.Reason
	}
	s := fmt.Sprintf("%s 第 %d 遍", f.Entry, f.Pass)
	if f.Node != "" {
		s += " · 节点 " + f.Node
	}
	if f.Reason != "" {
		s += "：" + f.Reason
	}
	return s
}

// recipeDir resolves a reference from the page: an installed name or
// example:<name>. Nothing else reaches the file system.
func (s *Server) recipeDir(ref string) (string, bool, error) {
	if name, ok := strings.CutPrefix(ref, examplePrefix); ok {
		for _, dir := range s.exampleDirs() {
			if filepath.Base(dir) == name {
				return dir, true, nil
			}
		}
		return "", true, failf(http.StatusNotFound, fmt.Sprintf("no example recipe %q", name))
	}
	if dir, ok := s.library().Dir(ref); ok {
		return dir, false, nil
	}
	return "", false, failf(http.StatusNotFound, fmt.Sprintf("no installed recipe %q", ref))
}

// importRecipe installs an uploaded zip (multipart field "file", or the
// raw body) through the library, whose unpack refuses unsafe archives.
func (s *Server) importRecipe(w http.ResponseWriter, r *http.Request) (any, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportBytes)
	var src io.Reader = r.Body
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		f, _, err := r.FormFile("file")
		if err != nil {
			return nil, failf(http.StatusBadRequest, "upload: "+err.Error())
		}
		defer f.Close()
		src = f
	}
	tmp, err := os.CreateTemp("", "aliceloop-import-*.zip")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, src)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, failf(http.StatusBadRequest, "upload: "+err.Error())
	}
	force := r.URL.Query().Get("force") == "1"
	if s.runningRecipe() != "" && force {
		return nil, failf(http.StatusConflict, "a run is in progress; replace the recipe after it ends")
	}
	in, err := s.library().Install(tmp.Name(), force)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "installed already") {
			status = http.StatusConflict
		}
		return nil, failf(status, err.Error())
	}
	return view(in.Name, "installed", in.Dir, in.Recipe, in.Err), nil
}

// exportRecipe packs a recipe into a zip download.
func (s *Server) exportRecipe(w http.ResponseWriter, r *http.Request) {
	handle(func(w http.ResponseWriter, r *http.Request) (any, error) {
		dir, _, err := s.recipeDir(r.PathValue("ref"))
		if err != nil {
			return nil, err
		}
		return nil, sendZip(w, dir)
	})(w, r)
}

// sendZip packs dir into memory first, so a recipe that does not load is
// a JSON error instead of a broken download.
func sendZip(w http.ResponseWriter, dir string) error {
	var buf bytes.Buffer
	l, err := recipe.Pack(dir, &buf)
	if err != nil {
		return failf(http.StatusConflict, err.Error())
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", l.Name+".zip"))
	w.Header().Set("Content-Length", fmt.Sprint(buf.Len()))
	_, err = w.Write(buf.Bytes())
	return err
}

func (s *Server) removeRecipe(_ http.ResponseWriter, r *http.Request) (any, error) {
	ref := r.PathValue("ref")
	if strings.HasPrefix(ref, examplePrefix) {
		return nil, failf(http.StatusBadRequest, "examples are part of the checkout and cannot be removed here")
	}
	if _, _, err := s.recipeDir(ref); err != nil {
		return nil, err
	}
	if s.runningRecipe() == ref {
		return nil, failf(http.StatusConflict, "the running run uses this recipe")
	}
	if err := s.library().Remove(ref); err != nil {
		return nil, err
	}
	return map[string]any{"removed": ref}, nil
}

// gameView is one game a recipe targets, with the remembered executable.
type gameView struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Platform string   `json:"platform"`
	Path     string   `json:"path"`
	Exists   bool     `json:"exists"`
	Recipes  []string `json:"recipes"`
}

var gameID = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func (s *Server) listGames(http.ResponseWriter, *http.Request) (any, error) {
	paths, err := s.games().All()
	if err != nil {
		return nil, err
	}
	byID := map[string]*gameView{}
	var order []string
	add := func(id, title, platform string) *gameView {
		if g := byID[id]; g != nil {
			return g
		}
		g := &gameView{ID: id, Title: title, Platform: platform, Path: paths[id], Recipes: []string{}}
		g.Exists = g.Path != "" && launch.Check(g.Path) == nil
		byID[id] = g
		order = append(order, id)
		return g
	}
	list, err := s.recipes()
	if err != nil {
		return nil, err
	}
	for _, v := range list {
		if v.Game.ID != "" {
			g := add(v.Game.ID, v.Game.Title, v.Game.Platform)
			g.Recipes = append(g.Recipes, v.Ref)
		}
	}
	for id := range paths {
		add(id, "", "")
	}
	out := []gameView{}
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return map[string]any{"games": out}, nil
}

// putGame remembers a game's executable; the path must be an existing
// file.
func (s *Server) putGame(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	if !gameID.MatchString(req.ID) {
		return nil, failf(http.StatusBadRequest, "game id must be lowercase letters, digits and underscores")
	}
	path, err := checkGamePath(req.Path)
	if err != nil {
		return nil, err
	}
	if err := s.games().Remember(req.ID, path); err != nil {
		return nil, err
	}
	return gameView{ID: req.ID, Path: path, Exists: true}, nil
}

// checkGamePath cleans a path typed or pasted on a page and requires an
// existing file.
func checkGamePath(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), `"'`)
	if p == "" {
		return "", failf(http.StatusBadRequest, "give the game's executable path")
	}
	if !filepath.IsAbs(p) {
		return "", failf(http.StatusBadRequest, "the path must be absolute: "+p)
	}
	if err := launch.Check(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", failf(http.StatusBadRequest, "no file at "+p)
		}
		return "", failf(http.StatusBadRequest, err.Error())
	}
	return filepath.Clean(p), nil
}
