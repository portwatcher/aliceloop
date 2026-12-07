package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/clarify"
	"github.com/portwatcher/aliceloop/pkg/jsonschema"
)

// AskUserArgs is ask_user.
type AskUserArgs struct {
	Reason    string             `json:"reason"`
	Questions []clarify.Question `json:"questions"`
}

// AskExeArgs is ask_exe_dir.
type AskExeArgs struct {
	Question string `json:"question"`
	Reask    bool   `json:"reask"`
}

// LaunchArgs is launch_game.
type LaunchArgs struct {
	WaitS int `json:"wait_s"`
}

// FindWindowArgs is find_window.
type FindWindowArgs struct {
	Title    *string `json:"title"`
	TimeoutS int     `json:"timeout_s"`
}

// FinishArgs is finish.
type FinishArgs struct {
	Summary string `json:"summary"`
}

// GapArgs is report_engine_gap.
type GapArgs struct {
	Need     string  `json:"need"`
	Tried    string  `json:"tried"`
	NodeKind *string `json:"node_kind"`
}

var questionAnnotations = jsonschema.Annotations{
	"AskUserArgs.reason":    {Description: "One sentence: why the build cannot continue without the answer."},
	"AskUserArgs.questions": {MinItems: jsonschema.Int(1), MaxItems: jsonschema.Int(clarify.MaxQuestions)},
	"Question.id":           {Pattern: "^[a-z0-9_]{1,64}$"},
	"Question.header":       {Description: "At most 12 characters."},
	"Question.question":     {Description: "One specific question about one fact only the user knows (their account, team, bindings, preferences)."},
	"Question.options":      {MaxItems: jsonschema.Int(clarify.MaxOptions), Description: "Suggestions; free text is always accepted."},
	"Question.kind":         {Enum: []any{clarify.KindPath}, Description: "path asks for an existing file; null for a text answer."},
}

func (b *Build) setupTools() {
	define(b, "ask_user", "Ask the user 1-4 questions only they can answer (their account, team, key bindings, which task they mean). Never ask for public game facts or for anything you can observe on the screen.",
		questionAnnotations, false, false, b.askUser)
	define(b, "ask_exe_dir", "Ask the user for the game's executable (a path question with an existence check) and store it per game.id in ~/.aliceloop/games.json. Returns the stored path without asking unless reask. Needs game.id in the recipe.",
		jsonschema.Annotations{"AskExeArgs.question": {Description: "The question shown to the user, naming the game."}}, false, false, b.askExe)
	define(b, "launch_game", "Start the game's executable (from ask_exe_dir) and wait wait_s seconds. An elevated game cannot be started from here; ask the user to start it.",
		jsonschema.Annotations{"LaunchArgs.wait_s": {Minimum: jsonschema.Float(0), Maximum: jsonschema.Float(300)}}, false, false, b.launchGame)
	define(b, "find_window", "Find the game window (title null uses game.window_title), waiting up to timeout_s, and connect the build's controller to it. Every live tool needs it.",
		jsonschema.Annotations{"FindWindowArgs.timeout_s": {Minimum: jsonschema.Float(0), Maximum: jsonschema.Float(300)}}, false, false, b.findWindow)
	define(b, "finish", "Claim the build is done. Ends the build verified when every done criterion holds; otherwise returns the open criteria and the build continues.",
		nil, false, false, b.finish)
	define(b, "report_engine_gap", "End the build because the task needs something no node or controller provides (a reserved node kind, an input the controllers lack). Say what is needed and what you tried. Never emulate a missing node with blind inputs.",
		jsonschema.Annotations{"GapArgs.node_kind": {Description: "The node kind or parameter you would need, if you know it; otherwise null."}}, false, false, b.reportGap)
}

func (b *Build) askUser(ctx context.Context, _ *Call, a AskUserArgs) (any, string, error) {
	if b.clarifier == nil {
		return nil, "", refuse("no user is reachable: proceed and record what you assume with recipe_patch assumptions")
	}
	req := clarify.Request{Round: b.questionRound(), Reason: a.Reason, Questions: a.Questions}
	if err := req.Validate(); err != nil {
		return nil, "", refuse("%v", err)
	}
	answers, err := b.clarifier.Ask(ctx, req)
	if err != nil {
		return nil, "", err
	}
	return map[string]any{"answers": clarify.Normalize(req, answers)}, fmt.Sprintf("%d answers", len(answers)), nil
}

func (b *Build) questionRound() int {
	n := 1
	for _, r := range b.S.Rounds {
		for _, c := range r.Calls {
			if c.Name == "ask_user" || c.Name == "ask_exe_dir" {
				n++
			}
		}
	}
	return n
}

func (b *Build) gameID() (string, error) {
	if b.recipe == nil || b.recipe.Game.ID == "" {
		return "", refuse("the recipe has no game.id yet: set the game block with recipe_patch first")
	}
	return b.recipe.Game.ID, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func (b *Build) askExe(ctx context.Context, _ *Call, a AskExeArgs) (any, string, error) {
	id, err := b.gameID()
	if err != nil {
		return nil, "", err
	}
	stored, err := b.games.Get(id)
	if err != nil {
		return nil, "", err
	}
	if exe := b.attachedExecutable(); exe != "" && !a.Reask && exe != stored {
		if err := b.games.Set(id, exe); err != nil {
			return nil, "", err
		}
		return map[string]any{"game_id": id, "exe": exe, "exists": true}, exe, nil
	}
	if stored != "" && isFile(stored) && !a.Reask {
		return map[string]any{"game_id": id, "exe": stored, "exists": true}, stored, nil
	}
	if b.clarifier == nil {
		return nil, "", refuse("no user is reachable and no executable is stored for %s: the owner passes --game PATH", id)
	}
	req := clarify.Request{Round: b.questionRound(), Questions: []clarify.Question{{ID: "exe", Header: "Game", Question: a.Question, Kind: clarify.KindPath}}}
	answers, err := b.clarifier.Ask(ctx, req)
	if err != nil {
		return nil, "", err
	}
	answers = clarify.Normalize(req, answers)
	exe := strings.Trim(strings.TrimSpace(answers[0].Text), `"'`)
	if answers[0].Skipped || !isFile(exe) {
		return nil, "", refuse("the user gave no existing file")
	}
	if err := b.games.Set(id, exe); err != nil {
		return nil, "", err
	}
	return map[string]any{"game_id": id, "exe": exe, "exists": true}, exe, nil
}

func (b *Build) launchGame(ctx context.Context, _ *Call, a LaunchArgs) (any, string, error) {
	id, err := b.gameID()
	if err != nil {
		return nil, "", err
	}
	exe, err := b.games.Get(id)
	if err != nil {
		return nil, "", err
	}
	if exe == "" || !isFile(exe) {
		return nil, "", refuse("no executable is known for %s: call ask_exe_dir first", id)
	}
	if b.launcher == nil {
		return nil, "", refuse("this build has no launcher: ask the user to start the game")
	}
	pid, err := b.launcher.Launch(ctx, exe, b.recipe.Game)
	if err != nil {
		return nil, "", refuse("could not start %s: %v (an elevated game must be started by the user)", exe, err)
	}
	if err := sleep(ctx, time.Duration(a.WaitS)*time.Second); err != nil {
		return nil, "", err
	}
	return map[string]any{"started": true, "pid": pid, "exe": exe}, fmt.Sprintf("started pid %d", pid), nil
}

func (b *Build) findWindow(ctx context.Context, _ *Call, a FindWindowArgs) (any, string, error) {
	title := deref(a.Title)
	if title == "" && b.recipe != nil {
		title = b.recipe.Game.WindowTitle
	}
	if title == "" {
		return nil, "", refuse("no title: pass one or set game.window_title")
	}
	deadline := time.Now().Add(time.Duration(a.TimeoutS) * time.Second)
	for {
		w, err := b.backend.Connect(ctx, title)
		if err == nil {
			b.S.Window = title
			remember(b.S.Measurements.Sizes, sizeKey(w.Width, w.Height), "window:"+w.Title)
			out := map[string]any{"found": true, "title": w.Title, "width": w.Width, "height": w.Height}
			summary := fmt.Sprintf("%s %dx%d", w.Title, w.Width, w.Height)
			scaled, err := b.scaleFrames(ctx)
			if err != nil {
				return nil, "", err
			}
			if scaled {
				out["frames"] = b.recipe.ClientSize
				summary += fmt.Sprintf(", frames scaled to %dx%d", b.recipe.ClientSize[0], b.recipe.ClientSize[1])
			}
			return out, summary, nil
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		// A connect stuck in native code was abandoned: retrying would
		// only meet it again.
		if errors.Is(err, ErrBackendTimeout) || errors.Is(err, ErrBackendBusy) {
			return nil, "", refuse("%v: the controller is unusable until it returns; report it, or end the cook so the owner can restart it", err)
		}
		if time.Now().After(deadline) {
			return map[string]any{"found": false, "error": err.Error()}, "not found: " + err.Error(), nil
		}
		if err := sleep(ctx, 2*time.Second); err != nil {
			return nil, "", err
		}
	}
}

// scaleFrames loads a recipe that has a client size (a derived one, a
// continued one) into the engine right after a connect, so even the first
// frame is scaled to that size, as a run scales it; it says whether it did.
func (b *Build) scaleFrames(ctx context.Context) (bool, error) {
	if b.recipe == nil || len(b.recipe.ClientSize) != 2 {
		return false, nil
	}
	if err := b.ensureLoaded(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (b *Build) finish(_ context.Context, _ *Call, a FinishArgs) (any, string, error) {
	report := b.done()
	if report.Verified {
		b.end(StatusVerified, "", a.Summary)
		return map[string]any{"verified": true}, "verified", nil
	}
	return map[string]any{"verified": false, "open": report.Open}, fmt.Sprintf("%d criteria open", len(report.Open)), nil
}

// reservedKinds are declared node kinds that fail validation as not
// implemented (design §8.4).
var reservedKinds = []string{"map_marker", "map_poi", "free_6dof"}

func classifyGap(a GapArgs) string {
	text := strings.ToLower(a.Need + " " + a.Tried + " " + deref(a.NodeKind))
	for _, k := range reservedKinds {
		if strings.Contains(text, k) || strings.Contains(text, "not implemented") {
			return "reserved_kind"
		}
	}
	for _, w := range []string{"drag", "gamepad", "controller op", "touch", "mouse button hold", "hold the mouse", "middle click", "double click"} {
		if strings.Contains(text, w) {
			return "controller_op"
		}
	}
	return "missing_node"
}

func (b *Build) reportGap(_ context.Context, _ *Call, a GapArgs) (any, string, error) {
	if strings.TrimSpace(a.Need) == "" {
		return nil, "", refuse("say what is needed")
	}
	gap := &EngineGap{Need: a.Need, Tried: a.Tried, NodeKind: deref(a.NodeKind), Class: classifyGap(a)}
	b.S.Gap = gap
	b.end(StatusEngineGap, "", a.Need)
	return map[string]any{"ended": StatusEngineGap, "class": gap.Class}, gap.Class + ": " + shorten(a.Need, 60), nil
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
