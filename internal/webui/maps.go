package webui

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Route maps are 3D maps built offline from walkthrough videos
// (docs/video-route.md): a sparse point cloud, the reference camera route
// split into segments, and optional overlays such as the frames of another
// video registered into the map. tools/routemap/export_map.py writes each one
// to ~/.aliceloop/maps/<name>/: map.json (route, overlays, notes) and, for
// clouds of millions of points, points.bin beside it; the Map page draws it.

// maxMapBytes bounds a map.json, maxPointsBytes a points.bin the console will serve.
const (
	maxMapBytes    = 64 << 20
	maxPointsBytes = 1 << 30
)

var mapName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// mapView is one map as the Map page lists it.
type mapView struct {
	Name    string         `json:"name"`
	Title   string         `json:"title"`
	Source  string         `json:"source,omitempty"`
	Stats   map[string]any `json:"stats,omitempty"`
	Bytes   int64          `json:"bytes"`
	Updated string         `json:"updated"`
	Error   string         `json:"error,omitempty"`
}

func (s *Server) mapsRoot() string { return filepath.Join(s.Home, "maps") }

func (s *Server) mapRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/maps", handle(func(http.ResponseWriter, *http.Request) (any, error) {
		list, err := s.maps()
		return map[string]any{"maps": list, "root": s.mapsRoot()}, err
	}))
	mux.HandleFunc("GET /api/maps/{name}", func(w http.ResponseWriter, r *http.Request) {
		s.serveMapFile(w, r, "map.json", "application/json; charset=utf-8", maxMapBytes)
	})
	mux.HandleFunc("GET /api/maps/{name}/points", func(w http.ResponseWriter, r *http.Request) {
		s.serveMapFile(w, r, "points.bin", "application/octet-stream", maxPointsBytes)
	})
}

// maps lists the map directories that hold a map.json, newest first. A map
// whose header cannot be read is still listed, with the error.
func (s *Server) maps() ([]mapView, error) {
	entries, err := os.ReadDir(s.mapsRoot())
	if errors.Is(err, fs.ErrNotExist) {
		return []mapView{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := []mapView{}
	for _, e := range entries {
		if !e.IsDir() || !mapName.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(s.mapsRoot(), e.Name(), "map.json")
		st, err := os.Stat(path)
		if err != nil || st.Size() > maxMapBytes {
			continue
		}
		v := mapView{Name: e.Name(), Title: e.Name(), Bytes: st.Size(), Updated: st.ModTime().UTC().Format(time.RFC3339)}
		var head struct {
			Title  string         `json:"title"`
			Source string         `json:"source"`
			Stats  map[string]any `json:"stats"`
		}
		if raw, err := os.ReadFile(path); err != nil {
			v.Error = err.Error()
		} else if err := json.Unmarshal(raw, &head); err != nil {
			v.Error = "map.json: " + err.Error()
		} else {
			if head.Title != "" {
				v.Title = head.Title
			}
			v.Source, v.Stats = head.Source, head.Stats
		}
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Updated > list[j].Updated })
	return list, nil
}

// serveMapFile sends one file of a map as it is; the page decodes the packed arrays.
func (s *Server) serveMapFile(w http.ResponseWriter, r *http.Request, file, ctype string, limit int64) {
	name := r.PathValue("name")
	if !mapName.MatchString(name) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid map name"})
		return
	}
	path := filepath.Join(s.mapsRoot(), name, file)
	f, err := os.Open(path)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "map " + name + ": " + file + " not found"})
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() > limit {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "map " + name + " is not readable"})
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, file, st.ModTime(), f)
}
