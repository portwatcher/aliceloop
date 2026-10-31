// Package harness cooks a recipe with a tool-use model until it is
// verified live (decision D3, docs/harness.md; `aliceloop cook`). The model observes the game,
// measures, patches the recipe and runs entries only through tools; the
// harness owns the caps, the measurements, the recipe file and the verdict.
// A tool never calls a model, and a recipe run never does either.
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
)

// Options configure a cook. Backend, Model, Guard and Caps are required.
type Options struct {
	// Root holds the sessions (~/.aliceloop/cooks).
	Root string
	// RecipeDir is the recipe directory the cook writes; the recipe is
	// named after its base name (RecipeName). CheckRecipeDir says whether
	// it starts a new recipe or continues one.
	RecipeDir string
	// TaskBook is what the recipe should do (or, with From, what to
	// change): a task file's text or a prompt typed inline.
	TaskBook string
	// Attachments are the files given with the task, typed by Attach. A
	// recipe is the base the cook derives from: Open copies it into
	// RecipeDir (which must hold no recipe.json) under the new name. Texts
	// are appended to the task, images become reference images (and are
	// copied under attachments/ for put_attachment, a world_map), an
	// executable answers ask_exe_dir, and other files are copied into the
	// recipe directory under attachments/, and a run's evidence is read
	// where it is (revise.go). The session and cook.json record them.
	// Ignored on Resume.
	Attachments []Attachment
	// Library resolves an installed recipe attached by name.
	Library recipe.Library
	Backend Backend
	Model   Model
	// Guard is the ledger every model request reserves on. Without one,
	// OpenGuard opens it once the session directory is known.
	Guard     *spend.Guard
	OpenGuard func(sessionDir string, spentUSD float64, invocation int) (*spend.Guard, error)
	Caps      Caps
	// Clarifier answers ask_user and ask_exe_dir; nil means no user.
	Clarifier clarify.Clarifier
	Games     *GameStore
	Launcher  Launcher
	// Out receives one line per tool call (nil discards).
	Out io.Writer
	// Resume continues the session in this directory.
	Resume string
	// Observe receives the build's events (nil for none); it runs on the
	// loop's goroutine and must not block.
	Observe func(Event)
}

// Build is one running cook session.
type Build struct {
	S   *Session
	Dir string

	backend   Backend
	model     Model
	guard     *spend.Guard
	caps      Caps
	clarifier clarify.Clarifier
	games     *GameStore
	launcher  Launcher
	out       io.Writer
	observe   func(Event)
	uploads   uploads

	recipe   *recipe.Recipe
	images   *images
	tools    []*tool
	byName   map[string]*tool
	loaded   bool
	show     []string
	started  time.Time
	log      *os.File
	logMu    sync.Mutex
	finished bool
	resumed  bool
	settle   time.Duration
}

var safeRecipeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// Open creates a session, or loads the one to resume, and reads the recipe
// directory.
func Open(o Options) (*Build, error) {
	if o.Backend == nil || o.Model == nil || (o.Guard == nil && o.OpenGuard == nil) {
		return nil, errors.New("a cook needs a backend, a model and a spend guard")
	}
	if err := o.Caps.Validate(); err != nil {
		return nil, err
	}
	b := &Build{backend: o.Backend, model: o.Model, guard: o.Guard, caps: o.Caps, clarifier: o.Clarifier,
		games: o.Games, launcher: o.Launcher, out: o.Out, observe: o.Observe, started: time.Now(), settle: defaultSettle}
	if b.out == nil {
		b.out = io.Discard
	}
	if o.Resume != "" {
		s, err := LoadSession(o.Resume)
		if err != nil {
			return nil, err
		}
		b.S, b.Dir, b.resumed = s, o.Resume, true
		b.S.Status, b.S.Cap, b.S.Reason = StatusRunning, "", ""
		b.markUnexecuted()
	} else {
		dir, err := filepath.Abs(o.RecipeDir)
		if err != nil {
			return nil, err
		}
		name, err := RecipeName(dir)
		if err != nil {
			return nil, err
		}
		if err := checkAttachments(o.Attachments); err != nil {
			return nil, err
		}
		atts := append([]Attachment(nil), o.Attachments...)
		runs, err := importRuns(atts)
		if err != nil {
			return nil, err
		}
		var from *Base
		for i, a := range atts {
			if a.Kind == AttachRecipe {
				if from, err = derive(a.Path, o.Library, dir, name); err != nil {
					return nil, err
				}
				atts[i].Stored = recipe.ManifestFile
			}
		}
		matchRecipe(runs, from, dir)
		task, err := placeFiles(atts, dir, o.TaskBook)
		if err != nil {
			return nil, err
		}
		id := NewSessionID(time.Now())
		b.Dir = filepath.Join(o.Root, name, id)
		if err := os.MkdirAll(b.Dir, 0o700); err != nil {
			return nil, err
		}
		b.S = newSession(id, name, dir, task)
		b.S.From, b.S.Attachments, b.S.Imported = from, atts, runs
	}
	b.S.Counters.Invocations++
	if b.guard == nil {
		g, err := o.OpenGuard(b.Dir, b.S.Counters.SpentUSD, b.S.Counters.Invocations)
		if err != nil {
			return nil, err
		}
		b.guard = g
	}
	b.images = newImages(b.Dir, b.caps.ImageLongSide, &b.S.Images)
	if err := b.storeImages(); err != nil {
		return nil, err
	}
	if err := b.readRecipe(); err != nil {
		return nil, err
	}
	b.registerTools()
	f, err := os.OpenFile(filepath.Join(b.Dir, "tools.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	b.log = f
	return b, b.S.save(b.Dir)
}

// SessionLedger opens the n-th invocation's own ledger, spend-<n>.json in
// the session directory, with what remains of the session's budget, so the
// budget covers the session across resumes and a resume with a larger one
// extends it explicitly. The rates price the configured model when the
// built-in table does not (spend.Rate).
func SessionLedger(budgetUSD float64, rates ...spend.Rate) func(string, float64, int) (*spend.Guard, error) {
	return func(dir string, spent float64, n int) (*spend.Guard, error) {
		left := budgetUSD - spent
		if left <= 0.000001 {
			return nil, fmt.Errorf("%w: the session already spent $%.4f of its $%.2f budget; resume with a larger --budget-usd", spend.ErrBudget, spent, budgetUSD)
		}
		return spend.Open(filepath.Join(dir, fmt.Sprintf("spend-%d.json", n)), left, rates...)
	}
}

// Close releases the tool log; the backend belongs to the caller.
func (b *Build) Close() error {
	if b.log == nil {
		return nil
	}
	return b.log.Close()
}

// markUnexecuted records the calls a stopped process never ran.
func (b *Build) markUnexecuted() {
	for i := range b.S.Rounds {
		for j := range b.S.Rounds[i].Calls {
			c := &b.S.Rounds[i].Calls[j]
			if !c.Executed {
				c.Executed = true
				c.Refused = true
				c.Result = `{"refused":"not executed: the cook stopped before this call ran; call it again if it is still needed"}`
				c.Summary = "not executed (the cook stopped)"
			}
		}
	}
}

// readRecipe loads recipe.json from the recipe directory when it exists.
// A missing file starts a draft; an unreadable one is an error.
func (b *Build) readRecipe() error {
	raw, err := os.ReadFile(filepath.Join(b.S.RecipeDir, recipe.ManifestFile))
	if errors.Is(err, os.ErrNotExist) {
		b.recipe = nil
		return nil
	}
	if err != nil {
		return err
	}
	var r recipe.Recipe
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return fmt.Errorf("%s: %w", recipe.ManifestFile, err)
	}
	b.recipe = &r
	b.loaded = false
	return nil
}

// draft is the recipe patches apply to: the current one, or an empty
// recipe named after the directory.
func (b *Build) draft() *recipe.Recipe {
	if b.recipe != nil {
		return b.recipe
	}
	return &recipe.Recipe{Version: recipe.Version, Name: b.S.Recipe}
}

// writeRecipe stores r (already validated) and marks the backend stale.
func (b *Build) writeRecipe(r *recipe.Recipe) error {
	if err := os.MkdirAll(b.S.RecipeDir, 0o755); err != nil {
		return err
	}
	if err := r.Write(b.S.RecipeDir); err != nil {
		return err
	}
	b.recipe = r
	b.loaded = false
	return nil
}

// ensureLoaded reloads the recipe into the backend after a change.
func (b *Build) ensureLoaded(ctx context.Context) error {
	if b.loaded || b.recipe == nil {
		return nil
	}
	if err := b.backend.Reload(ctx, b.S.RecipeDir); err != nil {
		return fmt.Errorf("load the recipe into the engine: %w", err)
	}
	b.loaded = true
	return nil
}

// record appends one tool event to tools.jsonl.
func (b *Build) record(c Call) {
	b.logMu.Lock()
	defer b.logMu.Unlock()
	e := evidence.Event{At: c.At, Kind: "harness.tool", Node: c.Name, OK: !c.Refused && !c.Failed,
		Detail: map[string]any{"call": c.Evidence(), "args": json.RawMessage(validJSON(c.Args)), "summary": c.Summary, "images": c.Images}}
	if c.Refused || c.Failed {
		e.Error = c.Summary
	}
	line, err := json.Marshal(e)
	if err == nil && b.log != nil {
		b.log.Write(append(line, '\n'))
	}
}

func validJSON(s string) string {
	if json.Valid([]byte(s)) {
		return s
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// printf writes one line for the person watching.
func (b *Build) printf(format string, args ...any) {
	fmt.Fprintf(b.out, format+"\n", args...)
}

// Status is the session's outcome so far.
func (b *Build) Status() (status, cap, reason string) { return b.S.Status, b.S.Cap, b.S.Reason }

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
