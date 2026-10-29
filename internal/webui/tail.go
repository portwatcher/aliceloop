package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// tailPoll is how often a run's evidence is read for new lines.
const tailPoll = 250 * time.Millisecond

// maxDetailBytes bounds an event's detail as streamed to the page.
const maxDetailBytes = 4 << 10

// rawEvent is one events.jsonl line with its detail kept as JSON.
type rawEvent struct {
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	Node   string          `json:"node,omitempty"`
	OK     bool            `json:"ok"`
	Detail json.RawMessage `json:"detail,omitempty"`
	Error  string          `json:"error,omitempty"`
	Frame  string          `json:"frame,omitempty"`
}

// runEvent is a line as the page receives it: where it was written
// ("run" for the start check and probes, or the entry pass directory), the
// frame's number when it saved one, and the classified screen.
type runEvent struct {
	Source      string          `json:"source"`
	At          time.Time       `json:"at"`
	Kind        string          `json:"kind"`
	Node        string          `json:"node,omitempty"`
	OK          bool            `json:"ok"`
	Error       string          `json:"error,omitempty"`
	Frame       int             `json:"frame,omitempty"`
	Screen      string          `json:"screen,omitempty"`
	Detail      json.RawMessage `json:"detail,omitempty"`
	DetailBytes int             `json:"detail_bytes,omitempty"`
}

// frameView is a judged frame of the run.
type frameView struct {
	N      int       `json:"n"`
	Kind   string    `json:"kind"`
	Node   string    `json:"node,omitempty"`
	Screen string    `json:"screen,omitempty"`
	At     time.Time `json:"at"`
	path   string
}

// entryPass is a pass of an entry as its evidence directory shows it.
type entryPass struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Pass  int    `json:"pass"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// tailer follows a run directory: events.jsonl of the run itself and of
// every entries/<NN>-<name>-<pass>/ directory, and each pass's run.json.
type tailer struct {
	dir     string
	offsets map[string]int64
	partial map[string][]byte
	passes  map[string]*entryPass
	emit    func(typ string, data any)
	frame   func(frameView) int
	screen  func(string)
}

func newTailer(dir string, emit func(string, any), frame func(frameView) int, screen func(string)) *tailer {
	return &tailer{dir: dir, offsets: map[string]int64{}, partial: map[string][]byte{}, passes: map[string]*entryPass{},
		emit: emit, frame: frame, screen: screen}
}

// poll reads what was appended since the last poll and emits it: new
// entry passes first, then the new lines of all files in time order, then
// passes that finished.
func (t *tailer) poll() {
	sources := []string{"run"}
	files := map[string]string{"run": filepath.Join(t.dir, "events.jsonl")}
	dirs, _ := os.ReadDir(filepath.Join(t.dir, "entries"))
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name() < dirs[j].Name() })
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		src := "entries/" + d.Name()
		sources = append(sources, src)
		files[src] = filepath.Join(t.dir, "entries", d.Name(), "events.jsonl")
		if t.passes[src] == nil {
			p := parsePass(d.Name())
			p.State = "running"
			t.passes[src] = &p
			t.emit("entry", p)
		}
	}
	var batch []runEvent
	for _, src := range sources {
		for _, line := range t.read(src, files[src]) {
			var e rawEvent
			if json.Unmarshal(line, &e) != nil {
				continue
			}
			batch = append(batch, t.convert(src, e))
		}
	}
	sort.SliceStable(batch, func(i, j int) bool { return batch[i].At.Before(batch[j].At) })
	for _, e := range batch {
		t.emit("event", e)
	}
	for _, src := range sources[1:] {
		p := t.passes[src]
		if p.State != "running" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(t.dir, src, "run.json"))
		if err != nil {
			continue
		}
		var rep struct {
			Success    bool   `json:"success"`
			Error      string `json:"error"`
			FailedNode string `json:"failed_node"`
			FailedText string `json:"failed_text"`
		}
		if json.Unmarshal(raw, &rep) != nil {
			continue
		}
		p.State = "passed"
		if !rep.Success {
			p.State, p.Error = "failed", strings.TrimSpace(rep.FailedNode+" "+firstNonEmpty(rep.FailedText, rep.Error))
		}
		t.emit("entry", *p)
	}
}

// read returns the complete lines appended to path since the last read.
func (t *tailer) read(src, path string) [][]byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(t.offsets[src], io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil || len(data) == 0 {
		return nil
	}
	t.offsets[src] += int64(len(data))
	data = append(t.partial[src], data...)
	cut := bytes.LastIndexByte(data, '\n')
	if cut < 0 {
		t.partial[src] = data
		return nil
	}
	t.partial[src] = append([]byte(nil), data[cut+1:]...)
	var out [][]byte
	for _, line := range bytes.Split(data[:cut], []byte{'\n'}) {
		if line = bytes.TrimSpace(line); len(line) > 0 {
			out = append(out, line)
		}
	}
	return out
}

func (t *tailer) convert(src string, e rawEvent) runEvent {
	out := runEvent{Source: src, At: e.At, Kind: e.Kind, Node: e.Node, OK: e.OK, Error: e.Error, Screen: screenOf(e.Detail)}
	if len(e.Detail) <= maxDetailBytes {
		out.Detail = e.Detail
	} else {
		out.DetailBytes = len(e.Detail)
	}
	if out.Screen != "" {
		t.screen(out.Screen)
	}
	if e.Frame != "" && !strings.Contains(e.Frame, "..") {
		dir := t.dir
		if src != "run" {
			dir = filepath.Join(t.dir, filepath.FromSlash(src))
		}
		out.Frame = t.frame(frameView{Kind: e.Kind, Node: e.Node, Screen: out.Screen, At: e.At, path: filepath.Join(dir, filepath.FromSlash(e.Frame))})
	}
	return out
}

// screenOf finds a classification in an event's detail: a probe's
// "screen" or AliceScreen's "classification.screen".
func screenOf(detail json.RawMessage) string {
	if len(detail) == 0 || detail[0] != '{' {
		return ""
	}
	var d struct {
		Screen         string `json:"screen"`
		Classification *struct {
			Screen string `json:"screen"`
		} `json:"classification"`
	}
	if json.Unmarshal(detail, &d) != nil {
		return ""
	}
	if d.Classification != nil && d.Classification.Screen != "" {
		return d.Classification.Screen
	}
	return d.Screen
}

// parsePass reads entries/<NN>-<name>-<pass>.
func parsePass(dir string) entryPass {
	p := entryPass{Name: dir}
	first, rest, ok := strings.Cut(dir, "-")
	if !ok {
		return p
	}
	cut := strings.LastIndexByte(rest, '-')
	if cut < 0 {
		return p
	}
	n, err1 := strconv.Atoi(first)
	pass, err2 := strconv.Atoi(rest[cut+1:])
	if err1 != nil || err2 != nil {
		return p
	}
	return entryPass{Index: n - 1, Name: rest[:cut], Pass: pass}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
