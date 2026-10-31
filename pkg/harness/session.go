package harness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/launch"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

// SessionVersion identifies the session.json format; LoadSession also reads
// LegacySessionVersion, the sessions of `aliceloop build`.
const (
	SessionVersion       = "aliceloop.cook/1"
	LegacySessionVersion = "aliceloop.build/1"
)

// Cook statuses (docs/contract.md C9).
const (
	StatusRunning   = "running"
	StatusVerified  = "verified"
	StatusCapped    = "capped"
	StatusEngineGap = "engine_gap"
	StatusStopped   = "stopped"
)

// Session is everything a cook has done, persisted after every model
// reply and every tool call so --resume continues where it stopped.
type Session struct {
	Version   string `json:"version"`
	ID        string `json:"id"`
	Recipe    string `json:"recipe"`
	RecipeDir string `json:"recipe_dir"`
	TaskBook  string `json:"task_book"`
	// From is the base recipe of a derived cook; Attachments are the
	// files given with the task and where the cook put them; Imported
	// are the attached runs (revise.go).
	From        *Base         `json:"from,omitempty"`
	Attachments []Attachment  `json:"attachments,omitempty"`
	Imported    []ImportedRun `json:"imported_runs,omitempty"`
	Created     time.Time     `json:"created"`
	Updated     time.Time     `json:"updated"`

	Status string     `json:"status"`
	Cap    string     `json:"cap,omitempty"`
	Gap    *EngineGap `json:"engine_gap,omitempty"`
	Reason string     `json:"reason,omitempty"`

	Rounds []Round `json:"rounds"`
	// WindowStart is the first round sent in full; earlier rounds travel
	// as one summary line per call.
	WindowStart int         `json:"window_start"`
	Images      []ImageInfo `json:"images"`

	Measurements  Measurements            `json:"measurements"`
	Confirmations map[string]Confirmation `json:"confirmations"`
	Passes        map[string]EntryPass    `json:"passes"`
	Assumptions   []Assumption            `json:"assumptions"`
	Runs          []string                `json:"runs"`

	Counters Counters `json:"counters"`
	// StartScreenSeen is the image on which game.start_screen was first
	// classified; input tools are disabled until it is set.
	StartScreenSeen string `json:"start_screen_seen,omitempty"`
	Window          string `json:"window,omitempty"`
}

// Round is one model reply and the calls it made.
type Round struct {
	N        int             `json:"n"`
	At       time.Time       `json:"at"`
	Text     string          `json:"text,omitempty"`
	Calls    []Call          `json:"calls"`
	Usage    transport.Usage `json:"usage"`
	SpendUSD float64         `json:"spend_usd"`
}

// Call is one tool call and its recorded result.
type Call struct {
	// ID is the model's call id; Seq numbers calls across the session and
	// names them as evidence (call-0012).
	ID       string    `json:"id"`
	Seq      int       `json:"seq"`
	Name     string    `json:"name"`
	Args     string    `json:"args"`
	Executed bool      `json:"executed"`
	Result   string    `json:"result,omitempty"`
	Summary  string    `json:"summary,omitempty"`
	Images   []string  `json:"images,omitempty"`
	Refused  bool      `json:"refused,omitempty"`
	Failed   bool      `json:"failed,omitempty"`
	At       time.Time `json:"at"`
	Duration float64   `json:"duration_s,omitempty"`
}

// Evidence is the call's evidence id.
func (c Call) Evidence() string { return fmt.Sprintf("call-%04d", c.Seq) }

// Counters accumulate over the session's life, resumes included.
type Counters struct {
	ToolCalls   int     `json:"tool_calls"`
	Inputs      int     `json:"inputs"`
	Requests    int     `json:"requests"`
	SpentUSD    float64 `json:"spent_usd"`
	Invocations int     `json:"invocations"`
	WallSeconds float64 `json:"wall_seconds"`
}

// EngineGap is what the model needs that no node provides.
type EngineGap struct {
	Need     string `json:"need"`
	Tried    string `json:"tried"`
	NodeKind string `json:"node_kind,omitempty"`
	Class    string `json:"class"`
}

// Confirmation is a screen or node that held on a live frame. Digest is the
// definition it held for; a later change makes it stale.
type Confirmation struct {
	Evidence string    `json:"evidence"`
	Image    string    `json:"image,omitempty"`
	Digest   string    `json:"digest"`
	At       time.Time `json:"at"`
}

// EntryPass is a passing live run of a manifest entry from the start
// screen, against the definitions its reachable nodes had (Digest).
type EntryPass struct {
	Run         string    `json:"run"`
	Digest      string    `json:"digest"`
	ObserveOnly bool      `json:"observe_only"`
	At          time.Time `json:"at"`
}

// Assumption is a value the model wrote without measuring it. Field names
// a frame-space value ("Read.Gems/recognition.roi") or is empty for a
// stated fact; Evidence closes it.
type Assumption struct {
	ID         string `json:"id"`
	Field      string `json:"field,omitempty"`
	Assumption string `json:"assumption"`
	Reason     string `json:"reason"`
	Verify     string `json:"verify"`
	Evidence   string `json:"evidence,omitempty"`
}

// Open reports whether the assumption still lacks evidence.
func (a Assumption) Open() bool { return a.Evidence == "" }

// sessionFile is the session's own file in its directory.
const sessionFile = "session.json"

func newSession(id, name, recipeDir, taskBook string) *Session {
	now := time.Now().UTC()
	return &Session{Version: SessionVersion, ID: id, Recipe: name, RecipeDir: recipeDir, TaskBook: taskBook,
		Created: now, Updated: now, Status: StatusRunning, Measurements: newMeasurements(),
		Confirmations: map[string]Confirmation{}, Passes: map[string]EntryPass{}}
}

// NewSessionID is sortable by start time and unique across processes.
func NewSessionID(now time.Time) string { return evidence.NewRunID(now) }

// save writes session.json atomically.
func (s *Session) save(dir string) error {
	s.Updated = time.Now().UTC()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	_, err = tmp.Write(append(b, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// The console's preview reads session.json while the build runs.
	return launch.ReplaceFile(name, filepath.Join(dir, sessionFile))
}

// LoadSession reads a session directory's session.json.
func LoadSession(dir string) (*Session, error) {
	b, err := os.ReadFile(filepath.Join(dir, sessionFile))
	if err != nil {
		return nil, err
	}
	var s Session
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", sessionFile, err)
	}
	if s.Version != SessionVersion && s.Version != LegacySessionVersion {
		return nil, fmt.Errorf("%s: unsupported version %q", sessionFile, s.Version)
	}
	if s.Confirmations == nil {
		s.Confirmations = map[string]Confirmation{}
	}
	if s.Passes == nil {
		s.Passes = map[string]EntryPass{}
	}
	s.Measurements.init()
	return &s, nil
}

// LatestSession returns the newest session directory under root/recipe.
func LatestSession(root, recipe string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(root, recipe))
	if err != nil {
		return "", err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(root, recipe, e.Name(), sessionFile)); err == nil {
				ids = append(ids, e.Name())
			}
		}
	}
	if len(ids) == 0 {
		return "", errors.New("no cook session to resume for " + recipe)
	}
	sort.Strings(ids)
	return filepath.Join(root, recipe, ids[len(ids)-1]), nil
}

// lastCall is the session's highest call sequence number.
func (s *Session) lastCall() int {
	n := 0
	for _, r := range s.Rounds {
		for _, c := range r.Calls {
			n = max(n, c.Seq)
		}
	}
	return n
}
