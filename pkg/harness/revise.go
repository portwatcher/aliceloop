package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// runFile is a run's record in its evidence directory.
const runFile = "run.json"

// maxRunFrames is how many judged frames a failed pass lists.
const maxRunFrames = 6

var (
	// runID is a name a run's evidence directory can have (evidence.NewRunID
	// makes 20261031T101500Z-3f9a1c2e): no separators, no glob characters.
	runID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	// passDir is an entry pass's directory under a run's entries/.
	passDir = regexp.MustCompile(`^[0-9]{2,}-[A-Za-z0-9_.-]{1,96}-[0-9]+$`)
)

// RunSummary is a recipe run's run.json (runrecipe.Record) as a cook
// reads it, decoded here so the harness does not depend on the runner.
type RunSummary struct {
	Recipe       string `json:"recipe"`
	RecipeDir    string `json:"recipe_dir"`
	RecipeDigest string `json:"recipe_digest,omitempty"`
	Game         struct {
		ID string `json:"id"`
	} `json:"game"`
	Started string       `json:"started"`
	Ended   string       `json:"ended"`
	Passed  bool         `json:"passed"`
	Error   string       `json:"error,omitempty"`
	Start   *RunStart    `json:"start,omitempty"`
	Entries []RunOutcome `json:"entries"`
}

// RunStart is a run's start-screen check.
type RunStart struct {
	Screen   string   `json:"screen"`
	Accepted bool     `json:"accepted"`
	Want     []string `json:"want"`
}

// RunOutcome is one pass of a manifest entry in a run.
type RunOutcome struct {
	Index    int         `json:"index"`
	Name     string      `json:"name"`
	Pass     int         `json:"pass"`
	Outcome  string      `json:"outcome"`
	Optional bool        `json:"optional,omitempty"`
	Error    string      `json:"error,omitempty"`
	Report   *PassReport `json:"report,omitempty"`
}

// PassReport is the report of one entry pass (agent.RunReport).
type PassReport struct {
	Dir        string `json:"dir"`
	Success    bool   `json:"success"`
	FailedNode string `json:"failed_node,omitempty"`
	FailedKind string `json:"failed_kind,omitempty"`
	FailedText string `json:"failed_text,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ReadRunSummary reads the run.json of a run's evidence directory. An
// entry pass's directory, or any other run.json, is refused.
func ReadRunSummary(dir string) (*RunSummary, error) {
	raw, err := os.ReadFile(filepath.Join(dir, runFile))
	if err != nil {
		return nil, err
	}
	return decodeRun(raw, dir)
}

func decodeRun(raw []byte, dir string) (*RunSummary, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, fmt.Errorf("%s: %w", runFile, err)
	}
	_, hasRecipe := keys["recipe"]
	_, hasEntries := keys["entries"]
	_, hasRunID := keys["run_id"]
	_, hasSuccess := keys["success"]
	switch {
	case hasRecipe && hasEntries:
	case !hasRecipe && (hasRunID || hasSuccess):
		return nil, fmt.Errorf("this is one entry pass of a run; attach the run's directory %s", filepath.Dir(filepath.Dir(dir)))
	default:
		return nil, fmt.Errorf("its %s is not the record of a recipe run (aliceloop run writes one with recipe and entries)", runFile)
	}
	var s RunSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", runFile, err)
	}
	return &s, nil
}

// runAttachment types a run's evidence directory: Name is the run id,
// Digest the SHA-256 of its run.json.
func runAttachment(given, dir string) (Attachment, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Attachment{}, err
	}
	raw, err := os.ReadFile(filepath.Join(abs, runFile))
	if err != nil {
		return Attachment{}, fmt.Errorf("attach %s: %w", given, err)
	}
	if _, err := decodeRun(raw, abs); err != nil {
		return Attachment{}, fmt.Errorf("attach %s: %w", given, err)
	}
	return Attachment{Path: abs, Kind: AttachRun, Name: filepath.Base(abs), Digest: recipe.Hash(raw)}, nil
}

// FindRun finds the evidence directory of run id under root, where runs
// are kept as <root>/<recipe>/<id>/run.json; exactly one must match. Not
// finding it is an error that wraps os.ErrNotExist.
func FindRun(root, id string) (string, error) {
	if !runID.MatchString(id) {
		return "", fmt.Errorf("%q is not a run id", id)
	}
	matches, err := filepath.Glob(filepath.Join(root, "*", id, runFile))
	if err != nil {
		return "", err
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no run %s under %s: %w", id, root, os.ErrNotExist)
	case 1:
		return filepath.Dir(matches[0]), nil
	}
	dirs := make([]string, len(matches))
	for i, m := range matches {
		dirs[i] = filepath.Dir(m)
	}
	return "", fmt.Errorf("run id %s names %d runs (%s): attach one by its directory", id, len(matches), strings.Join(dirs, ", "))
}

// ImportedRun is a run attached to a cook, recorded in session.json and
// cook.json: what it observed, for the model to revise the recipe from.
// Its evidence stays where it is; read_evidence reads it by the ids
// below. Nothing of its outcome counts for the done criteria.
type ImportedRun struct {
	ID           string `json:"id"`
	Dir          string `json:"dir"`
	Recipe       string `json:"recipe"`
	RecipeDigest string `json:"recipe_digest,omitempty"`
	// RecipeMatch says whether RecipeDigest is the digest of the recipe
	// the cook started from (its base, or the recipe.json it continues):
	// "same" or "other"; empty when either is unknown.
	RecipeMatch string       `json:"recipe_match,omitempty"`
	Game        string       `json:"game,omitempty"`
	Started     string       `json:"started,omitempty"`
	Ended       string       `json:"ended,omitempty"`
	Passed      bool         `json:"passed"`
	Error       string       `json:"error,omitempty"`
	Start       *RunStart    `json:"start,omitempty"`
	Entries     []RunPass    `json:"entries"`
	Failed      []FailedPass `json:"failed,omitempty"`
}

// RunPass is one entry pass of an imported run. EvidenceID is the
// read_evidence id of its directory, when it has one.
type RunPass struct {
	Entry      string `json:"entry"`
	Pass       int    `json:"pass"`
	Outcome    string `json:"outcome"`
	Optional   bool   `json:"optional,omitempty"`
	EvidenceID string `json:"evidence_id,omitempty"`
}

// FailedPass is a failed entry pass of an imported run, or its start
// check (Entry ""), with the last judged frames of its events.
type FailedPass struct {
	Entry      string     `json:"entry"`
	Pass       int        `json:"pass"`
	Optional   bool       `json:"optional,omitempty"`
	Node       string     `json:"node,omitempty"`
	Kind       string     `json:"kind,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	EvidenceID string     `json:"evidence_id"`
	Frames     []RunFrame `json:"frames,omitempty"`
}

// RunFrame is an AliceLoop event of a run that judged a frame.
type RunFrame struct {
	Kind  string `json:"kind"`
	Node  string `json:"node,omitempty"`
	Error string `json:"error,omitempty"`
	Frame string `json:"frame"`
}

// ReadRun reads a run's evidence directory: its record, its entry passes
// and its failures, without their frames.
func ReadRun(dir string) (ImportedRun, error) {
	s, err := ReadRunSummary(dir)
	if err != nil {
		return ImportedRun{}, err
	}
	id := filepath.Base(dir)
	r := ImportedRun{ID: id, Dir: dir, Recipe: s.Recipe, RecipeDigest: s.RecipeDigest, Game: s.Game.ID, Started: s.Started, Ended: s.Ended,
		Passed: s.Passed, Error: s.Error, Start: s.Start, Entries: []RunPass{}}
	if st := s.Start; st != nil && !st.Accepted {
		r.Failed = append(r.Failed, FailedPass{Kind: "start_screen", EvidenceID: id,
			Reason: fmt.Sprintf("the screen was %s, the recipe starts on %s", firstNonEmpty(st.Screen, "unknown"), strings.Join(st.Want, " or "))})
	}
	for _, e := range s.Entries {
		p := RunPass{Entry: e.Name, Pass: e.Pass, Outcome: e.Outcome, Optional: e.Optional}
		if sub := fmt.Sprintf("%02d-%s-%d", e.Index+1, e.Name, e.Pass); passDir.MatchString(sub) && isDir(filepath.Join(dir, "entries", sub)) {
			p.EvidenceID = id + "/" + sub
		}
		r.Entries = append(r.Entries, p)
		if e.Outcome != "failed" {
			continue
		}
		f := FailedPass{Entry: e.Name, Pass: e.Pass, Optional: e.Optional, Reason: e.Error, EvidenceID: firstNonEmpty(p.EvidenceID, id)}
		if rep := e.Report; rep != nil {
			f.Node, f.Kind = rep.FailedNode, rep.FailedKind
			f.Reason = firstNonEmpty(rep.FailedText, firstNonEmpty(rep.Error, e.Error))
		}
		r.Failed = append(r.Failed, f)
	}
	return r, nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// Stop is the failure that ended the run: its last failure that is not
// of an optional entry (an optional one does not stop a run), else its
// last; nil when nothing failed.
func (r ImportedRun) Stop() *FailedPass {
	for i := len(r.Failed) - 1; i >= 0; i-- {
		if !r.Failed[i].Optional {
			return &r.Failed[i]
		}
	}
	if len(r.Failed) > 0 {
		return &r.Failed[len(r.Failed)-1]
	}
	return nil
}

// Outcome is one line on how the run ended.
func (r ImportedRun) Outcome() string {
	f := r.Stop()
	switch {
	case r.Passed:
		return "passed"
	case f == nil:
		return "failed: " + firstNonEmpty(r.Error, "no reason recorded")
	case f.Entry == "":
		return "failed at the start check: " + f.Reason
	}
	at := fmt.Sprintf("failed at entry %s pass %d", f.Entry, f.Pass)
	if f.Node != "" {
		at += ", node " + f.Node
		if f.Kind != "" {
			at += " (" + f.Kind + ")"
		}
	}
	return at + ": " + firstNonEmpty(f.Reason, "no reason recorded")
}

// ids are the read_evidence ids of the run and of its failed passes.
func (r ImportedRun) ids() []string {
	out := []string{r.ID}
	for _, f := range r.Failed {
		if !slices.Contains(out, f.EvidenceID) {
			out = append(out, f.EvidenceID)
		}
	}
	return out
}

// readFrames lists the last judged frames of each failed pass.
func (r *ImportedRun) readFrames() {
	for i := range r.Failed {
		if dir, err := r.evidenceDir(r.Failed[i].EvidenceID); err == nil {
			r.Failed[i].Frames = lastFrames(dir, maxRunFrames)
		}
	}
}

// lastFrames are the last n AliceLoop events of a run directory that
// judged a frame; Maa's own events are left out.
func lastFrames(dir string, n int) []RunFrame {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []RunFrame
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e RunFrame
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Frame == "" || strings.HasPrefix(e.Kind, "maa.") {
			continue
		}
		e.Error = shorten(e.Error, 160)
		if out = append(out, e); len(out) > n {
			out = out[1:]
		}
	}
	return out
}

// evidenceDir resolves an evidence id of the run: its id is the run's own
// directory (the record and the start check), <id>/<NN>-<entry>-<pass>
// one entry pass under entries/. Nothing else resolves.
func (r ImportedRun) evidenceDir(id string) (string, error) {
	top, sub, nested := strings.Cut(id, "/")
	if top != r.ID {
		return "", fmt.Errorf("%q is not an evidence id of run %s", id, r.ID)
	}
	if !nested {
		return r.Dir, nil
	}
	if !passDir.MatchString(sub) {
		return "", fmt.Errorf("%q is not an entry pass of run %s (<NN>-<entry>-<pass>)", sub, r.ID)
	}
	dir := filepath.Join(r.Dir, "entries", sub)
	if !isDir(dir) {
		return "", fmt.Errorf("run %s has no entry pass %s", r.ID, sub)
	}
	return dir, nil
}

// importRuns reads the runs attached to a new session and marks them
// stored as "run": their evidence is read where it is.
func importRuns(atts []Attachment) ([]ImportedRun, error) {
	var out []ImportedRun
	for i := range atts {
		a := &atts[i]
		if a.Kind != AttachRun {
			continue
		}
		r, err := ReadRun(a.Path)
		if err != nil {
			return nil, fmt.Errorf("attached run %s: %w", a.Path, err)
		}
		r.readFrames()
		a.Stored = AttachRun
		out = append(out, r)
	}
	return out, nil
}

// matchRecipe compares each run's recipe digest with the digest of the
// recipe the cook starts from: the base's, or that of the recipe.json in
// dir when the cook continues one.
func matchRecipe(runs []ImportedRun, from *Base, dir string) {
	digest := ""
	if from != nil {
		digest = from.Digest
	} else if raw, err := os.ReadFile(filepath.Join(dir, recipe.ManifestFile)); err == nil {
		digest = recipe.Hash(raw)
	}
	for i := range runs {
		switch r := &runs[i]; {
		case r.RecipeDigest == "" || digest == "":
		case r.RecipeDigest == digest:
			r.RecipeMatch = "same"
		default:
			r.RecipeMatch = "other"
		}
	}
}

// importedDir resolves an evidence id of an attached run.
func (b *Build) importedDir(id string) (string, error) {
	top, _, _ := strings.Cut(id, "/")
	for _, r := range b.S.Imported {
		if r.ID == top {
			return r.evidenceDir(id)
		}
	}
	return "", fmt.Errorf("no run %q in this session or among the attached runs", id)
}

// importedText is what the task message says about an attached run.
func (b *Build) importedText(a Attachment) string {
	i := slices.IndexFunc(b.S.Imported, func(r ImportedRun) bool { return r.Dir == a.Path })
	if i < 0 {
		return fmt.Sprintf("\nAttached run %s (%s): its record was not read.", a.Name, a.Path)
	}
	r := b.S.Imported[i]
	var s strings.Builder
	fmt.Fprintf(&s, "\nAttached run %s of recipe %s on game %s (evidence %s), started %s, ended %s: %s.",
		r.ID, r.Recipe, firstNonEmpty(r.Game, "?"), r.Dir, firstNonEmpty(r.Started, "?"), firstNonEmpty(r.Ended, "?"), r.Outcome())
	switch {
	case r.RecipeMatch == "same":
		s.WriteString(" The run was against this very recipe.json.")
	case r.RecipeMatch == "other":
		s.WriteString(" It ran against another version of it: check node names before trusting them.")
	case r.RecipeDigest == "":
		s.WriteString(" Its run.json predates recipe_digest, so the version it ran is unknown: check node names before trusting them.")
	default:
		s.WriteString(" This cook starts from no recipe to compare it with.")
	}
	if st := r.Start; st != nil {
		verdict := "accepted"
		if !st.Accepted {
			verdict = "not accepted"
		}
		fmt.Fprintf(&s, "\nStart check: screen %s, %s (the recipe starts on %s).", firstNonEmpty(st.Screen, "unknown"), verdict, strings.Join(st.Want, " or "))
	}
	if len(r.Entries) > 0 {
		s.WriteString("\nEntry passes:")
		for _, e := range r.Entries {
			opt := ""
			if e.Optional {
				opt = ", optional"
			}
			fmt.Fprintf(&s, "\n- %s pass %d: %s%s (id %s)", e.Entry, e.Pass, e.Outcome, opt, firstNonEmpty(e.EvidenceID, "none"))
		}
	}
	for _, f := range r.Failed {
		where := fmt.Sprintf("entry %s pass %d", f.Entry, f.Pass)
		if f.Entry == "" {
			where = "the start check"
		}
		fmt.Fprintf(&s, "\nFailed: %s", where)
		if f.Node != "" {
			fmt.Fprintf(&s, " at node %s", f.Node)
			if f.Kind != "" {
				fmt.Fprintf(&s, " (%s)", f.Kind)
			}
		}
		fmt.Fprintf(&s, ": %s. read_evidence ids: %s (the run: its record and start check)", firstNonEmpty(f.Reason, "no reason recorded"), r.ID)
		if f.EvidenceID != r.ID {
			fmt.Fprintf(&s, ", %s (this pass: events, task, frames)", f.EvidenceID)
		}
		if len(f.Frames) > 0 {
			fmt.Fprintf(&s, ". Its last judged frames (read_evidence part frame, run %s):", f.EvidenceID)
			for _, fr := range f.Frames {
				fmt.Fprintf(&s, "\n  %s: %s", fr.Frame, fr.Kind)
				if fr.Node != "" {
					fmt.Fprintf(&s, " at %s", fr.Node)
				}
				if fr.Error != "" {
					fmt.Fprintf(&s, " (%s)", fr.Error)
				}
			}
		}
	}
	s.WriteString("\nNothing of this run counts for the done criteria.")
	return s.String()
}

// importedStatus is the status line of each attached run.
func (b *Build) importedStatus() string {
	var s strings.Builder
	for _, r := range b.S.Imported {
		fmt.Fprintf(&s, "Attached run %s (%s): %s; read_evidence ids %s. Its outcome counts for nothing here.\n",
			r.ID, firstNonEmpty(r.Started, "?"), shorten(r.Outcome(), 240), strings.Join(r.ids(), ", "))
	}
	return s.String()
}

// reviseGuide is appended to the guide when runs are attached.
const reviseGuide = `

# Revising from a run
The task attaches the evidence of one or more runs of a recipe (the task message and the status name them): what the game did while the recipe ran with no model. Their judged frames are live frames of the game's client, captured by AliceLoop's own controller: once read_evidence part frame registers one, measure and test on it exactly as on a screenshot (ocr, template_match, color_match, test_node).
Start from the failed entry: read_evidence its pass's events (node set to the failed node first, then without), then its frames; find why the node missed or why the screen was not the expected one, and fix the data: an roi, a label, a signature, a missing screen, a recovery, a wait. Change only what the failure needs.
Nothing of a run's outcome counts for the done criteria: every entry, the ones that passed in the run included, must pass again in this cook's run_entry from the start screen.
When the failure is the game's state and not the data (a daily already claimed, a resource at zero, a full bag), say so with ask_user before changing the recipe.`
