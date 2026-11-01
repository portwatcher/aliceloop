package maaext

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// With a dialog over every page entered, the chain still reaches its goal
// without a model, and 确认 is never tapped.
func TestMenuChainClosesEveryDialogWithoutAModel(t *testing.T) {
	run, err := evidence.Open(t.TempDir(), "popups", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	face := func(size float64) (font.Face, error) { return cjkFace(t, size), nil }
	world, err := sim.NewMenuWorld(sim.Perturbations{Popups: &sim.Popups{Rate: 1}}, 1, face)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := recipe.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	components := &Components{Catalog: loaded.Catalog(), Decider: &preferDecider{label: "角色"}, Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: world, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Run(ctx, loaded.Entry); err != nil {
		t.Fatalf("%v\n%s", err, eventsTail(t, run.Dir))
	}
	rec := world.Record()
	if !world.Reached() || rec.Popups < 4 || len(rec.Traps) != 0 {
		t.Fatalf("record %+v", rec)
	}
}

// frameDecider ranks like preferDecider and keeps the frames it was sent.
type frameDecider struct {
	preferDecider
	frames [][]byte
}

func (d *frameDecider) RankVisualChoices(ctx context.Context, state, rules string, choices []nav.Choice, frame []byte) ([]decider.ScoredChoice, error) {
	d.frames = append(d.frames, frame)
	return d.RankChoices(ctx, state, rules, choices)
}

// Through Maa, the frame a decision was made on reaches the decider as a PNG.
func TestDecideSendsItsFrameThroughMaa(t *testing.T) {
	run, err := evidence.Open(t.TempDir(), "decide", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := recipe.MenuChain().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	choose := &frameDecider{preferDecider: preferDecider{label: "角色"}}
	components := &Components{Catalog: loaded.Catalog(), Decider: choose, Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: menu, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Run(ctx, loaded.Entry); err != nil {
		t.Fatalf("%v\n%s", err, eventsTail(t, run.Dir))
	}
	if len(choose.frames) != 1 || choose.calls != 1 {
		t.Fatalf("%d frames, %d calls", len(choose.frames), choose.calls)
	}
	img, err := png.Decode(bytes.NewReader(choose.frames[0]))
	if err != nil || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 360 {
		t.Fatalf("frame: %v, %v", img, err)
	}
}

// The blocker override names the decision and returns to it once resolved.
func TestDecideBlockerSaysWhatWasDecidedAndDecidesAgain(t *testing.T) {
	over := decideBlocker("Decide.Main", node.Decision{Eligible: []string{"Tap.A", "Tap.B"}, Chosen: "Tap.A"}, "main")
	raw, err := json.Marshal(over)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]struct {
		OnError []string `json:"on_error"`
		Next    []string `json:"next"`
		Action  struct {
			Param struct {
				Custom string             `json:"custom_action"`
				Params node.ResolveParams `json:"custom_action_param"`
			} `json:"param"`
		} `json:"action"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	task := decideBlockerTask("Decide.Main")
	if d := got["Decide.Main"]; len(d.OnError) != 1 || d.OnError[0] != task {
		t.Fatalf("decide node %+v", d)
	}
	b := got[task]
	if len(b.Next) != 1 || b.Next[0] != "Decide.Main" || b.Action.Param.Custom != node.Resolve {
		t.Fatalf("blocker node %+v", b)
	}
	p := b.Action.Param.Params
	if err := p.Validate(); err != nil || p.Kind != "unknown_screen" {
		t.Fatalf("params %+v: %v", p, err)
	}
	for _, want := range []string{"Tap.A", "Tap.B", `"main"`} {
		if !strings.Contains(p.Reason, want) {
			t.Fatalf("reason %q lacks %s", p.Reason, want)
		}
	}
}

// leaveDecider ranks the first candidate and then moves the world off the
// page the decision was made on, so the narrowed next list finds nothing.
type leaveDecider struct{ leave func() }

func (d leaveDecider) Name() string { return "leave" }
func (d leaveDecider) RankChoices(_ context.Context, _, _ string, choices []nav.Choice) ([]decider.ScoredChoice, error) {
	d.leave()
	return []decider.ScoredChoice{{ChoiceID: choices[0].ID, Probability: 1}}, nil
}

// runMenuThroughADecisionThatGoesStale runs the chain with the page changing
// right after Decide.Main decided, and returns the blockers it raised.
func runMenuThroughADecisionThatGoesStale(t *testing.T, r recipe.Recipe) []resolveDetail {
	t.Helper()
	run, err := evidence.Open(t.TempDir(), "decide", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	leave := func() {
		if err := menu.Tap(ctx, 66, 96); err != nil {
			t.Error(err)
		}
	}
	components := &Components{Catalog: loaded.Catalog(), Decider: leaveDecider{leave}, Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: menu, Ctx: ctx}, Components: components, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, err := s.Run(ctx, loaded.Entry)
	if err == nil || task.Success {
		t.Fatalf("the run passed: %+v", task)
	}
	if err := run.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(run.Dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var blockers []resolveDetail
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e struct {
			evidence.Event
			Detail resolveDetail `json:"detail"`
		}
		// Only AliceResolve's detail has this shape; other events' details
		// are skipped by the kind check.
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Kind == node.Resolve && !e.OK && e.Error == "" {
			blockers = append(blockers, e.Detail)
		}
	}
	return blockers
}

// A decide node that narrowed its next list and then finds nothing raises a
// blocker with the screen recorded, instead of ending the task silently.
func TestDecideThatNarrowedToNothingRaisesABlocker(t *testing.T) {
	blockers := runMenuThroughADecisionThatGoesStale(t, recipe.MenuChain())
	if len(blockers) != 1 {
		t.Fatalf("blockers %+v", blockers)
	}
	b := blockers[0].Blocker
	if b.Kind != "unknown_screen" || b.Node != decideBlockerTask("Decide.Main") || b.Screen != "character" {
		t.Fatalf("blocker %+v", b)
	}
	if !strings.Contains(b.Reason, "Decide.Main chose Tap.Character") || !strings.Contains(b.Reason, `"main"`) {
		t.Fatalf("reason %q", b.Reason)
	}
}

// A recipe's own on_error stays the recipe's choice.
func TestDecideKeepsTheRecipesOwnOnError(t *testing.T) {
	r := recipe.MenuChain()
	for i := range r.Nodes {
		if r.Nodes[i].Name == "Decide.Main" {
			r.Nodes[i].OnError = []recipe.Ref{{Node: "Blocked"}}
		}
	}
	blockers := runMenuThroughADecisionThatGoesStale(t, r)
	if len(blockers) != 1 || blockers[0].Blocker.Node != "Blocked" {
		t.Fatalf("blockers %+v", blockers)
	}
}
