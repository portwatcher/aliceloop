package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/rehearse"
)

const regressUsage = "usage: aliceloop regress RECIPE_DIR --set FILE --frames DIR [--min 0.97] [--baseline RUN] [--node NAME] [--out DIR]"

// regressCommand is the regression gate (docs/state-design.md §10.5): the
// recipe decides the frames of a labelled set as a rehearsal does, and the
// decisions and the state's fields are scored against the labels. Every
// frame scored wrong is attributed to the first layer wrong on it, and a
// baseline run says which frames a change broke or fixed. It exits with an
// error when the decisions or a field score under --min, or when anything
// the baseline had right broke.
func regressCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("regress", flag.ContinueOnError)
	setPath := fs.String("set", "", "the labelled set: JSONL, one {frame, t, decisions, facts} a line")
	framesDir := fs.String("frames", "", "directory the set's frame files are in")
	minRate := fs.Float64("min", 0.97, "the gate: the least share of decisions and of each field right")
	baseline := fs.String("baseline", "", "an earlier regress run's directory: report what broke and what was fixed")
	nodeName := fs.String("node", "", "the recipe's dispatch node (default: its entry)")
	out := fs.String("out", "", "output directory (default ~/.aliceloop/runs/regress/TIME)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *setPath == "" || *framesDir == "" || *minRate <= 0 || *minRate > 1 {
		return errors.New(regressUsage)
	}
	set, err := rehearse.ReadSet(*setPath)
	if err != nil {
		return err
	}
	if len(set) == 0 {
		return fmt.Errorf("%s has no labelled frames", *setPath)
	}
	loaded, err := recipe.Load(pos[0])
	if err != nil {
		return err
	}
	dispatch := *nodeName
	if dispatch == "" {
		dispatch = loaded.Entry
	}
	plan, err := rehearse.NewPlan(loaded.Recipe, dispatch)
	if err != nil {
		return err
	}
	var before *rehearse.Regression
	if *baseline != "" {
		raw, err := os.ReadFile(filepath.Join(*baseline, "regress.json"))
		if err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
		before = &rehearse.Regression{}
		if err := json.Unmarshal(raw, before); err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
	}
	if *out == "" {
		*out = filepath.Join(config.HomeDir(), "runs", "regress", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	frames := make([]rehearse.Frame, len(set))
	for i, l := range set {
		frames[i] = rehearse.Frame{T: l.T, Path: filepath.Join(*framesDir, l.Frame)}
	}
	size := image.Pt(0, 0)
	if len(loaded.ClientSize) == 2 {
		size = image.Pt(loaded.ClientSize[0], loaded.ClientSize[1])
	}
	first, err := loadFrame(frames[0].Path, size)
	if err != nil {
		return err
	}
	clock := &videoClock{}
	test, observe, closeBackend, err := rehearsalBackend(ctx, c, pos[0], first, clock.Now)
	if err != nil {
		return err
	}
	defer closeBackend()
	fmt.Fprintf(stdout, "regress %s on %s: %d labelled frames; output %s\n", loaded.Name, *setPath, len(set), *out)
	decisions, err := decideAll(ctx, plan, frames, size, test, observe, clock, filepath.Join(*out, "decisions.jsonl"), stdout)
	if err != nil {
		return err
	}
	for i := range decisions {
		decisions[i].Frame = set[i].Frame
	}
	g, err := rehearse.Compare(set, decisions, loaded.Recipe, before)
	if err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(g, "", " ")
	if err := os.WriteFile(filepath.Join(*out, "regress.json"), raw, 0o644); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(*out, "regress.md"))
	if err != nil {
		return err
	}
	title := fmt.Sprintf("%s on %s", loaded.Name, filepath.Base(*setPath))
	if err := g.WriteMarkdown(f, title, *minRate); err != nil {
		f.Close()
		return err
	}
	f.Close()
	if _, err := writeStateReport(*out, decisions); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "decisions %d of %d right", g.Decisions.Right, g.Decisions.Of)
	for _, s := range g.Fields {
		fmt.Fprintf(stdout, "; %s %d of %d", s.Name, s.Right, s.Of)
	}
	fmt.Fprintf(stdout, "\nreport: %s\n", filepath.Join(*out, "regress.md"))
	if warn := repeatedRepairs(filepath.Join(pos[0], "repairs.jsonl"), 3); warn != "" {
		fmt.Fprintln(stdout, warn)
	}
	if !g.Pass(*minRate) {
		return fmt.Errorf("regress: below the gate of %.0f%% or broke what the baseline had right (%d misses, %d broken)", *minRate*100, len(g.Misses), len(g.Broken))
	}
	return nil
}

// Repair is one line of a recipe's repairs.jsonl (docs/iteration.md): what
// was found, the layer it was attributed to, what was changed (Target: the
// field, node or reading changed), and what the regression said after.
type Repair struct {
	Date    string `json:"date"`
	Finding string `json:"finding"`
	Layer   string `json:"layer"`
	Target  string `json:"target"`
	Change  string `json:"change"`
	Result  string `json:"result"`
}

// repeatedRepairs warns when the last n repairs all changed the same
// target: the rule says to stop patching it and change the structure.
func repeatedRepairs(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var targets []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r Repair
		if json.Unmarshal([]byte(sc.Text()), &r) == nil && r.Target != "" {
			targets = append(targets, r.Target)
		}
	}
	if len(targets) < n {
		return ""
	}
	last := targets[len(targets)-n:]
	for _, t := range last[1:] {
		if t != last[0] {
			return ""
		}
	}
	return fmt.Sprintf("note: the last %d repairs (%s) all changed %s: change the structure instead of patching it again (docs/iteration.md)",
		n, filepath.Base(path), strings.TrimSpace(last[0]))
}
