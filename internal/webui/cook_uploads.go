package webui

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/harness"
)

// Files dropped, pasted or picked on the Cook page carry their contents,
// not their paths, so the page uploads them into a staging area first:
// ~/.aliceloop/drafts/.staging/<stage>/<item>/<path>. A stage is one start
// form; an item is one dropped file or folder. Once an item is complete,
// harness.Attach types it from disk like a pasted path, and the start
// request names the staged files (startCookRequest.Staged). The dot keeps
// the staging area apart from every draft name.

// Limits of staged uploads: a file as large as a recipe archive member,
// and a stage (everything one start form uploads) as large as a recipe.
const (
	maxStagedFile  = 256 << 20
	maxStagedBytes = 1 << 30
	maxStagedFiles = 10000
	maxStagedPath  = 512
	// stageTTL is how long an unused stage is kept; the sessions that used
	// its files have read them by then (harness.Open types and copies them).
	stageTTL = 14 * 24 * time.Hour
)

var stageID = regexp.MustCompile(`^[0-9a-f]{16,32}$`)

// windowsReserved are names Windows maps to devices in any directory.
var windowsReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

// stageUsage is what a stage holds, counted as files arrive.
type stageUsage struct {
	bytes int64
	files int
}

func (s *Server) stagingRoot() string { return filepath.Join(s.Home, "drafts", ".staging") }

func (s *Server) uploadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cooks/uploads", handle(s.stageFile))
	mux.HandleFunc("POST /api/cooks/uploads/{stage}/{item}", handle(s.finishItem))
	mux.HandleFunc("DELETE /api/cooks/uploads/{stage}/{item}", handle(s.removeItem))
	mux.HandleFunc("POST /api/cooks/attachments", handle(s.typePaths))
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// checkUploadPath refuses a relative path that could leave the item or
// that Windows cannot hold: the rules of recipe install, plus device names
// and trailing dots or spaces.
func checkUploadPath(p string) ([]string, error) {
	if p == "" || len(p) > maxStagedPath {
		return nil, fmt.Errorf("a file name must be 1–%d bytes", maxStagedPath)
	}
	if strings.ContainsAny(p, "\\:*?\"<>|\x00") || strings.HasPrefix(p, "/") {
		return nil, fmt.Errorf("unsafe file name %q: no backslashes, drive letters, absolute paths or reserved characters", p)
	}
	parts := strings.Split(p, "/")
	if len(parts) > 32 {
		return nil, fmt.Errorf("%q is nested too deeply", p)
	}
	for _, seg := range parts {
		switch {
		case seg == "" || seg == "." || seg == "..":
			return nil, fmt.Errorf("unsafe file name %q: empty, . or .. segment", p)
		case strings.TrimRight(seg, ". ") != seg:
			return nil, fmt.Errorf("unsafe file name %q: a segment ends in a dot or space", p)
		case windowsReserved.MatchString(seg):
			return nil, fmt.Errorf("unsafe file name %q: %s is a device name on Windows", p, seg)
		}
		for _, r := range seg {
			if r < 0x20 {
				return nil, fmt.Errorf("unsafe file name %q: control character", p)
			}
		}
	}
	return parts, nil
}

// noLinks refuses a path below root that passes through a link.
func noLinks(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("outside the staging area")
	}
	cur := root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 || info.Mode()&fs.ModeIrregular != 0 {
			return fmt.Errorf("%s is a link", cur)
		}
	}
	return nil
}

// stageFile is POST /api/cooks/uploads?stage=&item=&path=: one file's
// bytes as the request body. An empty stage or item starts a new one; the
// response names both, so a folder's files share its item.
func (s *Server) stageFile(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	stage, item := q.Get("stage"), q.Get("item")
	parts, err := checkUploadPath(q.Get("path"))
	if err != nil {
		return nil, failf(http.StatusBadRequest, err.Error())
	}
	if strings.EqualFold(filepath.Ext(parts[len(parts)-1]), ".exe") {
		return nil, failf(http.StatusBadRequest, "a game's .exe is not uploaded: type its path in the game step, or pick a remembered game")
	}
	if stage == "" {
		stage = newID()
		s.pruneStages()
	}
	if item == "" {
		item = newID()
	}
	if !stageID.MatchString(stage) || !stageID.MatchString(item) {
		return nil, failf(http.StatusBadRequest, "bad stage or item id")
	}
	if r.ContentLength < 0 {
		return nil, failf(http.StatusLengthRequired, "an upload states its Content-Length")
	}
	if r.ContentLength > maxStagedFile {
		return nil, failf(http.StatusRequestEntityTooLarge, fmt.Sprintf("%s is larger than %d MiB", q.Get("path"), maxStagedFile>>20))
	}
	root := s.stagingRoot()
	dst := filepath.Join(append([]string{root, stage, item}, parts...)...)
	if err := s.reserve(stage, r.ContentLength); err != nil {
		return nil, err
	}
	n, err := writeStaged(root, dst, http.MaxBytesReader(w, r.Body, maxStagedFile))
	s.settle(stage, r.ContentLength, n, err == nil)
	if err != nil {
		var mb *http.MaxBytesError
		if errors.As(err, &mb) {
			return nil, failf(http.StatusRequestEntityTooLarge, fmt.Sprintf("%s is larger than %d MiB", q.Get("path"), maxStagedFile>>20))
		}
		return nil, failf(http.StatusBadRequest, "upload "+q.Get("path")+": "+err.Error())
	}
	return map[string]any{"stage": stage, "item": item, "path": strings.Join(parts, "/"), "size": n}, nil
}

// reserve counts a file of size bytes (-1: unknown) against the stage's
// caps before it is written.
func (s *Server) reserve(stage string, size int64) error {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	u, ok := s.stages[stage]
	if !ok {
		u = measureStage(filepath.Join(s.stagingRoot(), stage))
	}
	if u.files+1 > maxStagedFiles {
		return failf(http.StatusRequestEntityTooLarge, fmt.Sprintf("more than %d files in one cook's uploads", maxStagedFiles))
	}
	if size > 0 && u.bytes+size > maxStagedBytes {
		return failf(http.StatusRequestEntityTooLarge, fmt.Sprintf("the uploads would pass %d MiB, the size of a recipe", maxStagedBytes>>20))
	}
	u.files++
	u.bytes += max(size, 0)
	s.stages[stage] = u
	return nil
}

// settle replaces the reservation with what was written, or drops it.
func (s *Server) settle(stage string, reserved, written int64, ok bool) {
	s.stageMu.Lock()
	defer s.stageMu.Unlock()
	u := s.stages[stage]
	u.bytes -= max(reserved, 0)
	if ok {
		u.bytes += written
	} else {
		u.files--
	}
	s.stages[stage] = u
}

func measureStage(dir string) stageUsage {
	var u stageUsage
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				u.bytes += info.Size()
				u.files++
			}
		}
		return nil
	})
	return u
}

// writeStaged writes a new regular file; an existing name is refused, so
// a folder cannot list a file twice. A file over the stage's remaining
// room is cut off by the body limit and removed.
func writeStaged(root, dst string, body io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	if err := noLinks(root, dst); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return 0, errors.New("uploaded twice")
	}
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return n, err
}

// stagedView is a typed attachment as the page shows it: Ref is what the
// start request lists (staged files) or the path it pastes (typed paths).
type stagedView struct {
	Ref string `json:"ref"`
	harness.Attachment
	Base *baseView `json:"base,omitempty"`
	Run  *runView  `json:"run,omitempty"`
}

// finishItem types a complete item: a file by harness.Attach; a folder
// holding recipe.json as a base recipe; any other folder as one
// attachment per file inside it.
func (s *Server) finishItem(_ http.ResponseWriter, r *http.Request) (any, error) {
	stage, item := r.PathValue("stage"), r.PathValue("item")
	if !stageID.MatchString(stage) || !stageID.MatchString(item) {
		return nil, failf(http.StatusBadRequest, "bad stage or item id")
	}
	dir := filepath.Join(s.stagingRoot(), stage, item)
	top, err := os.ReadDir(dir)
	if err != nil || len(top) != 1 {
		return nil, failf(http.StatusNotFound, "no upload "+stage+"/"+item)
	}
	ref := stage + "/" + item
	path := filepath.Join(dir, top[0].Name())
	var out []stagedView
	if top[0].IsDir() {
		if _, err := os.Stat(filepath.Join(path, "recipe.json")); err != nil {
			out, err = s.typeFolder(ref, dir, path)
			if err != nil {
				os.RemoveAll(dir)
				return nil, err
			}
			return map[string]any{"attachments": out}, nil
		}
	}
	v, err := s.typeOne(ref, path)
	if err != nil {
		os.RemoveAll(dir)
		return nil, failf(http.StatusBadRequest, stagedError(err, dir))
	}
	return map[string]any{"attachments": []stagedView{v}}, nil
}

// typeFolder types each file of a folder that is not a recipe.
func (s *Server) typeFolder(ref, itemDir, folder string) ([]stagedView, error) {
	out := []stagedView{}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, _ := filepath.Rel(itemDir, p)
		v, err := s.typeOne(ref+"/"+filepath.ToSlash(rel), p)
		if err != nil {
			return failf(http.StatusBadRequest, stagedError(err, itemDir))
		}
		out = append(out, v)
		return nil
	})
	return out, err
}

// stagedError names an uploaded file by its own path, not the staging
// area's.
func stagedError(err error, itemDir string) string {
	return strings.ReplaceAll(err.Error(), itemDir+string(filepath.Separator), "")
}

func (s *Server) typeOne(ref, path string) (stagedView, error) {
	a, err := s.attacher().Attach(path)
	if err != nil {
		return stagedView{}, err
	}
	return s.describe(ref, a)
}

// describe is a typed attachment as the page shows it: a base recipe's
// manifest, a run's outcome.
func (s *Server) describe(ref string, a harness.Attachment) (stagedView, error) {
	v := stagedView{Ref: ref, Attachment: a}
	var err error
	switch a.Kind {
	case harness.AttachRecipe:
		v.Base, err = s.describeBase(a.Path)
	case harness.AttachRun:
		v.Run, err = describeRun(a.Path)
	}
	return v, err
}

func (s *Server) removeItem(_ http.ResponseWriter, r *http.Request) (any, error) {
	stage, item := r.PathValue("stage"), r.PathValue("item")
	if !stageID.MatchString(stage) || !stageID.MatchString(item) {
		return nil, failf(http.StatusBadRequest, "bad stage or item id")
	}
	dir := filepath.Join(s.stagingRoot(), stage, item)
	freed := measureStage(dir)
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	s.stageMu.Lock()
	if u, ok := s.stages[stage]; ok {
		u.bytes -= freed.bytes
		u.files -= freed.files
		s.stages[stage] = u
	}
	s.stageMu.Unlock()
	return map[string]any{"removed": stage + "/" + item}, nil
}

// stagedPath resolves a reference the start request lists: stage/item for
// the item's one file or folder, stage/item/path for a file inside it.
func (s *Server) stagedPath(ref string) (string, error) {
	stage, rest, _ := strings.Cut(ref, "/")
	item, inner, _ := strings.Cut(rest, "/")
	if !stageID.MatchString(stage) || !stageID.MatchString(item) {
		return "", failf(http.StatusBadRequest, "bad staged file "+ref)
	}
	dir := filepath.Join(s.stagingRoot(), stage, item)
	if inner == "" {
		top, err := os.ReadDir(dir)
		if err != nil || len(top) != 1 {
			return "", failf(http.StatusBadRequest, "no staged file "+ref+"; add it again")
		}
		return filepath.Join(dir, top[0].Name()), nil
	}
	parts, err := checkUploadPath(inner)
	if err != nil {
		return "", failf(http.StatusBadRequest, err.Error())
	}
	p := filepath.Join(append([]string{dir}, parts...)...)
	if err := noLinks(s.stagingRoot(), p); err != nil {
		return "", failf(http.StatusBadRequest, err.Error())
	}
	if _, err := os.Stat(p); err != nil {
		return "", failf(http.StatusBadRequest, "no staged file "+ref+"; add it again")
	}
	return p, nil
}

// pruneStages removes stages untouched for stageTTL.
func (s *Server) pruneStages() {
	entries, err := os.ReadDir(s.stagingRoot())
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && e.IsDir() && stageID.MatchString(e.Name()) && time.Since(info.ModTime()) > stageTTL {
			os.RemoveAll(filepath.Join(s.stagingRoot(), e.Name()))
			s.stageMu.Lock()
			delete(s.stages, e.Name())
			s.stageMu.Unlock()
		}
	}
}

// attacher types attachments with the library and the runs root, so an
// installed recipe's name and a bare run id work like paths.
func (s *Server) attacher() harness.Attacher {
	return harness.Attacher{Library: s.library(), RunsRoot: s.runsRoot()}
}

// attachPath types a path pasted on the page, an installed recipe's name,
// a run id, or example:<name> (a library card's 派生).
func (s *Server) attachPath(p string) (harness.Attachment, error) {
	p = strings.Trim(strings.TrimSpace(p), `"'`)
	if strings.HasPrefix(p, examplePrefix) {
		dir, _, err := s.recipeDir(p)
		if err != nil {
			return harness.Attachment{}, err
		}
		p = dir
	}
	a, err := s.attacher().Attach(p)
	if err != nil {
		return a, failf(http.StatusBadRequest, err.Error())
	}
	return a, nil
}

// typePaths is POST /api/cooks/attachments {paths}: what each pasted path
// or recipe name would be as an attachment, or why it cannot be one. The
// start request types them again.
func (s *Server) typePaths(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Paths []string `json:"paths"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	type typed struct {
		Given string      `json:"given"`
		View  *stagedView `json:"attachment,omitempty"`
		Error string      `json:"error,omitempty"`
	}
	out := []typed{}
	for _, p := range req.Paths {
		t := typed{Given: p}
		a, err := s.attachPath(p)
		if err == nil {
			var v stagedView
			v, err = s.describe(strings.Trim(strings.TrimSpace(p), `"'`), a)
			t.View = &v
		}
		if err != nil {
			t.View, t.Error = nil, err.Error()
		}
		out = append(out, t)
	}
	return map[string]any{"attachments": out}, nil
}
