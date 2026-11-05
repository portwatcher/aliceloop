package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"
)

// Live localization: `aliceloop locate` writes one JSON line per frame to
// ~/.aliceloop/maps/<name>/live/locate-<time>.jsonl; the Map page polls this
// route for the lines after the offset it has read and draws the fixes.

var liveName = regexp.MustCompile(`^locate-[0-9-]{1,40}\.jsonl$`)

// maxLiveChunk bounds one answer; a page that fell behind reads on.
const maxLiveChunk = 512 << 10

// liveActive is how recently the log must have grown to count as running.
const liveActive = 5 * time.Second

// liveFix is the part of a locate line the page draws.
type liveFix struct {
	T       float64   `json:"t"`
	State   string    `json:"state"`
	Mode    string    `json:"mode,omitempty"`
	Inliers int       `json:"inliers"`
	P       []float64 `json:"p,omitempty"`
	F       []float64 `json:"f,omitempty"`
	Yaw     float64   `json:"yaw"`
	Pitch   float64   `json:"pitch"`
	RouteT  float64   `json:"route_t"`
	Offset  float64   `json:"offset"`
	MS      float64   `json:"ms"`
	RoundMS float64   `json:"round_ms"`
}

type liveChunk struct {
	File   string    `json:"file"`
	Offset int64     `json:"offset"`
	Size   int64     `json:"size"`
	Active bool      `json:"active"`
	Reset  bool      `json:"reset,omitempty"`
	Fixes  []liveFix `json:"fixes"`
}

func (s *Server) mapLiveRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/maps/{name}/live", handle(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		name := r.PathValue("name")
		if !mapName.MatchString(name) {
			return nil, failf(http.StatusBadRequest, "invalid map name")
		}
		after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if r.URL.Query().Get("after") == "" {
			after, err = 0, nil
		}
		if err != nil || after < 0 {
			return nil, failf(http.StatusBadRequest, "after must be a byte offset")
		}
		return s.mapLive(name, r.URL.Query().Get("file"), after)
	}))
}

// mapLive reads the newest locate log from offset after, or from its start
// when the page last read another file.
func (s *Server) mapLive(name, file string, after int64) (liveChunk, error) {
	out := liveChunk{Fixes: []liveFix{}}
	dir := filepath.Join(s.mapsRoot(), name, "live")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out, nil // no live session yet
	}
	var logs []string
	for _, e := range entries {
		if !e.IsDir() && liveName.MatchString(e.Name()) {
			logs = append(logs, e.Name())
		}
	}
	if len(logs) == 0 {
		return out, nil
	}
	sort.Strings(logs) // locate-YYYYMMDD-HHMMSS sorts by time
	out.File = logs[len(logs)-1]
	if file != out.File {
		after, out.Reset = 0, file != ""
	}
	f, err := os.Open(filepath.Join(dir, out.File))
	if err != nil {
		return out, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return out, err
	}
	out.Size, out.Offset = st.Size(), after
	out.Active = time.Since(st.ModTime()) < liveActive
	if after >= st.Size() {
		return out, nil
	}
	buf := make([]byte, min(st.Size()-after, maxLiveChunk))
	n, err := f.ReadAt(buf, after)
	if err != nil && err != io.EOF {
		return out, err
	}
	buf = buf[:n]
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return out, nil // a line still being written
	}
	for _, line := range bytes.Split(buf[:end], []byte("\n")) {
		var row struct {
			T        float64            `json:"t"`
			State    string             `json:"state"`
			Mode     string             `json:"mode"`
			Inliers  int                `json:"inliers"`
			Position []float64          `json:"position"`
			Forward  []float64          `json:"forward"`
			Yaw      float64            `json:"yaw_deg"`
			Pitch    float64            `json:"pitch_deg"`
			RouteT   float64            `json:"route_t"`
			Offset   float64            `json:"route_offset"`
			MS       map[string]float64 `json:"ms"`
			RoundMS  float64            `json:"round_ms"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		fx := liveFix{T: row.T, State: row.State, Mode: row.Mode, Inliers: row.Inliers, Yaw: row.Yaw, Pitch: row.Pitch,
			RouteT: row.RouteT, Offset: row.Offset, MS: row.MS["total"], RoundMS: row.RoundMS}
		if len(row.Position) == 3 && len(row.Forward) == 3 {
			fx.P, fx.F = row.Position, row.Forward
		}
		out.Fixes = append(out.Fixes, fx)
	}
	out.Offset = after + int64(end) + 1
	return out, nil
}
