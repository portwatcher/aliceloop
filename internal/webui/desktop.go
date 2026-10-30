package webui

import (
	"net/http"
	"strconv"
	"sync"
	"time"
)

// In the desktop window (internal/desktop) the console gets what a browser
// page cannot: the paths of files dropped on the window, which WebView2
// hands MyGo beside the page's own drop event, and the native file dialog,
// which can pick a game's .exe or a whole folder. The page asks for them
// over HTTP; in a browser the routes say there is no window.

// dropWait bounds how long the page waits for a drop's paths.
const dropWait = 3 * time.Second

type nativeBridge struct {
	mu   sync.Mutex
	pick func(folder bool) ([]string, error)
	seq  int
	last []string
	// changed is closed and replaced on each drop.
	changed chan struct{}
}

// SetPicker gives the console the window's native file dialog (folder:
// pick directories); nil when the window closes. internal/desktop calls it.
func (s *Server) SetPicker(pick func(folder bool) ([]string, error)) {
	s.native.mu.Lock()
	s.native.pick = pick
	s.native.mu.Unlock()
}

// FilesDropped records the paths of files dropped on the desktop window.
// It runs on the window's thread and does not block.
func (s *Server) FilesDropped(paths []string) {
	n := &s.native
	n.mu.Lock()
	n.seq++
	n.last = append([]string(nil), paths...)
	if n.changed != nil {
		close(n.changed)
	}
	n.changed = make(chan struct{})
	n.mu.Unlock()
}

func (s *Server) desktopRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/desktop", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		n := &s.native
		n.mu.Lock()
		defer n.mu.Unlock()
		return map[string]any{"window": n.pick != nil, "drop_seq": n.seq}, nil
	}))
	mux.HandleFunc("GET /api/desktop/drop", handle(s.waitDrop))
	mux.HandleFunc("POST /api/desktop/pick", handle(s.pickFiles))
}

// waitDrop is GET /api/desktop/drop?after=N: the paths of the first drop
// after N, waiting up to dropWait for it; no paths when none came.
func (s *Server) waitDrop(_ http.ResponseWriter, r *http.Request) (any, error) {
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	n := &s.native
	deadline := time.NewTimer(dropWait)
	defer deadline.Stop()
	for {
		n.mu.Lock()
		if n.seq > after {
			out := map[string]any{"seq": n.seq, "paths": n.last}
			n.mu.Unlock()
			return out, nil
		}
		if n.changed == nil {
			n.changed = make(chan struct{})
		}
		changed := n.changed
		n.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			return map[string]any{"seq": after, "paths": []string{}}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
}

// pickFiles is POST /api/desktop/pick {folder}: the native open dialog of
// the desktop window. It blocks until the person closes the dialog; a
// cancel is an empty list.
func (s *Server) pickFiles(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Folder bool `json:"folder"`
	}
	if err := readJSON(w, r, &req); err != nil {
		return nil, err
	}
	s.native.mu.Lock()
	pick := s.native.pick
	s.native.mu.Unlock()
	if pick == nil {
		return nil, failf(http.StatusConflict, "no desktop window: the console runs in a browser")
	}
	paths, err := pick(req.Folder)
	if err != nil {
		return nil, failf(http.StatusInternalServerError, "file dialog: "+err.Error())
	}
	if paths == nil {
		paths = []string{}
	}
	return map[string]any{"paths": paths}, nil
}
