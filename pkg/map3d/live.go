package map3d

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// LiveRow is one line of a live log: the frame's time and source and the
// service's fix. The console's Map page reads a map's newest live log.
type LiveRow struct {
	At      time.Time `json:"at"`
	T       float64   `json:"t"`
	Source  string    `json:"source,omitempty"`
	RoundMS float64   `json:"round_ms"`
	Fix
}

// LiveLog appends fixes to <map dir>/live/locate-<time>.jsonl.
type LiveLog struct {
	Path string
	mu   sync.Mutex
	f    *os.File
	enc  *json.Encoder
}

// OpenLiveLog creates a new live log under dir/live, or at path when set.
func OpenLiveLog(dir, path string) (*LiveLog, error) {
	if path == "" {
		path = filepath.Join(dir, "live", "locate-"+time.Now().Format("20060102-150405")+".jsonl")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &LiveLog{Path: path, f: f, enc: json.NewEncoder(f)}, nil
}

func (l *LiveLog) Write(r LiveRow) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.enc.Encode(r)
}

func (l *LiveLog) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
