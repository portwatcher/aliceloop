package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// RunEntryArgs is run_entry.
type RunEntryArgs struct {
	Entry         string `json:"entry"`
	TimeoutS      int    `json:"timeout_s"`
	ObserveOnly   bool   `json:"observe_only"`
	StopOnBlocker bool   `json:"stop_on_blocker"`
}

// EvidenceArgs is read_evidence.
type EvidenceArgs struct {
	Run    string  `json:"run"`
	Part   string  `json:"part"`
	Node   *string `json:"node"`
	Frame  *string `json:"frame"`
	Offset int     `json:"offset"`
	Limit  int     `json:"limit"`
}

// ClickArgs is click.
type ClickArgs struct {
	X          int     `json:"x"`
	Y          int     `json:"y"`
	ExpectText *string `json:"expect_text"`
}

// KeyArgs is key.
type KeyArgs struct {
	Key string `json:"key"`
}

// ScrollArgs is scroll.
type ScrollArgs struct {
	X       int `json:"x"`
	Y       int `json:"y"`
	Notches int `json:"notches"`
}

// HoldArgs is key_hold.
type HoldArgs struct {
	Key string `json:"key"`
	MS  int    `json:"ms"`
}

// DragArgs is drag: press at x, y, move to x2, y2 over ms, release.
type DragArgs struct {
	X  int `json:"x"`
	Y  int `json:"y"`
	X2 int `json:"x2"`
	Y2 int `json:"y2"`
	MS int `json:"ms"`
}

// DefaultAvoid are labels exploration input never presses, besides the
// recipe's own avoid list: real-money purchases, account and data actions.
var DefaultAvoid = []string{"充值", "支付", "付款", "购买", "兑换", "删除", "注销", "退出登录", "Top Up", "Pay", "Purchase", "Buy", "Delete", "Log Out"}

// defaultSettle is how long an input's after-frame waits.
const defaultSettle = 800 * time.Millisecond

const keyPattern = `^([A-Z0-9]|F[1-9]|F1[0-2]|SPACE|ENTER|ESC|TAB|SHIFT|CTRL|ALT|UP|DOWN|LEFT|RIGHT|BACKSPACE)$`

func (b *Build) liveTools() {
	define(b, "run_entry", "Run one entry of the recipe live through Maa's Tasker (no model is called during a run) and return the outcome, the frame's screen before it, the classified screen sequence, the AliceLoop events, the failing node and reason, and judged frames as image ids. observe_only is for entries that send no input. A pass counts for the done criteria only from game.start_screen with stop_on_blocker.",
		jsonschema.Annotations{"RunEntryArgs.timeout_s": {Minimum: jsonschema.Float(1), Maximum: jsonschema.Float(1800)}}, true, false, b.runEntry)
	define(b, "read_evidence", "Read a run's evidence: summary (run.json), events (events.jsonl, optionally of one node), task (Maa's node list) or one judged frame as a live image id. run is a run_entry run of this cook, or an attached run's id (its record and start check) or <id>/<NN>-<entry>-<pass> (one entry pass).",
		jsonschema.Annotations{"EvidenceArgs.part": {Enum: []any{"summary", "events", "task", "frame"}}, "EvidenceArgs.frame": {Description: "For part frame: the frame path an event names (frames/0003-x.png); otherwise null."},
			"EvidenceArgs.offset": {Minimum: jsonschema.Float(0)}, "EvidenceArgs.limit": {Minimum: jsonschema.Float(1), Maximum: jsonschema.Float(50)}}, false, false, b.readEvidence)
	define(b, "click", "Tap one point of the live window (full-frame pixels) after an OCR of a fresh frame: refused on an avoid label, or when expect_text is not under the point. Returns the after-frame.",
		nil, true, true, b.click)
	define(b, "key", "Tap one key on the live window; refused while an avoid label is visible. Returns the after-frame.",
		jsonschema.Annotations{"KeyArgs.key": {Pattern: keyPattern}}, true, true, b.key)
	define(b, "scroll", "Turn the mouse wheel at a point (positive scrolls down); refused while an avoid label is visible. Returns the after-frame.",
		jsonschema.Annotations{"ScrollArgs.notches": {Minimum: jsonschema.Float(-10), Maximum: jsonschema.Float(10)}}, true, true, b.scroll)
	define(b, "key_hold", "Hold one key for ms milliseconds; refused while an avoid label is visible. Returns the after-frame.",
		jsonschema.Annotations{"HoldArgs.key": {Pattern: keyPattern}, "HoldArgs.ms": {Minimum: jsonschema.Float(50), Maximum: jsonschema.Float(5000)}}, true, true, b.keyHold)
	define(b, "drag", "Press the left button (a touch) at x, y, move to x2, y2 over ms milliseconds and release there (full-frame pixels), after an OCR of a fresh frame: refused when either end lies on an avoid label. Pans a map or moves a slider. Returns the after-frame.",
		jsonschema.Annotations{"DragArgs.ms": {Minimum: jsonschema.Float(50), Maximum: jsonschema.Float(5000)}}, true, true, b.drag)
}

func (b *Build) avoidLabels() []string {
	out := append([]string(nil), DefaultAvoid...)
	if b.recipe != nil {
		out = append(out, b.recipe.Avoid...)
	}
	return out
}

func avoided(text string, labels []string) string {
	for _, l := range labels {
		if l != "" && strings.Contains(strings.ToLower(text), strings.ToLower(l)) {
			return l
		}
	}
	return ""
}

// guardInput OCRs a fresh frame and refuses input that could press an
// avoided label. With points (a click's, a drag's two ends), each must lie
// inside the frame, only text under one of them counts and expect, when
// set, must be under one; without, any avoided label refuses.
func (b *Build) guardInput(ctx context.Context, points []image.Point, expect string) ([]string, error) {
	img, err := b.backend.Capture(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range points {
		if !p.In(img.Bounds()) {
			return nil, refuse("the point (%d, %d) lies outside the %dx%d frame", p.X, p.Y, img.Bounds().Dx(), img.Bounds().Dy())
		}
	}
	got, err := b.backend.Recognize(ctx, img, recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{}})
	if err != nil {
		return nil, fmt.Errorf("OCR before input: %w", err)
	}
	labels := b.avoidLabels()
	var under []string
	for _, h := range got.Hits {
		box := image.Rect(h.Box[0]-3, h.Box[1]-3, h.Box[0]+h.Box[2]+3, h.Box[1]+h.Box[3]+3)
		if points != nil && !slices.ContainsFunc(points, func(p image.Point) bool { return p.In(box) }) {
			continue
		}
		if l := avoided(h.Text, labels); l != "" {
			if points != nil {
				return nil, refuse("the point lies on %q, which contains the avoid label %q", h.Text, l)
			}
			return nil, refuse("the avoid label %q is visible (%q at %v): input is refused on this screen", l, h.Text, h.Box)
		}
		under = append(under, h.Text)
	}
	if expect != "" && !slices.ContainsFunc(under, func(t string) bool { return strings.Contains(t, expect) }) {
		return nil, refuse("%q is not under the point (found %q): take a fresh screenshot", expect, under)
	}
	return under, nil
}

// afterInput counts the input, waits, and returns the after-frame.
func (b *Build) afterInput(ctx context.Context, c *Call, under []string) (any, string, error) {
	b.S.Counters.Inputs++
	if err := sleep(ctx, b.settle); err != nil {
		return nil, "", err
	}
	img, err := b.backend.Capture(ctx)
	if err != nil {
		return nil, "", err
	}
	info, screen, err := b.addLive(ctx, img, c.Name, c.Evidence())
	if err != nil {
		return nil, "", err
	}
	b.showImage(info.ID, nil)
	out := map[string]any{"image": info.ID, "screen": nullable(screen), "inputs_left": b.caps.MaxInputs - b.S.Counters.Inputs}
	if under != nil {
		out["under"] = under
	}
	return out, fmt.Sprintf("%s %s", info.ID, screen), nil
}

func (b *Build) click(ctx context.Context, c *Call, a ClickArgs) (any, string, error) {
	under, err := b.guardInput(ctx, []image.Point{{X: a.X, Y: a.Y}}, deref(a.ExpectText))
	if err != nil {
		return nil, "", err
	}
	if err := b.backend.Click(ctx, a.X, a.Y); err != nil {
		return nil, "", err
	}
	if under == nil {
		under = []string{}
	}
	return b.afterInput(ctx, c, under)
}

func (b *Build) key(ctx context.Context, c *Call, a KeyArgs) (any, string, error) {
	if _, err := b.guardInput(ctx, nil, ""); err != nil {
		return nil, "", err
	}
	if err := b.backend.Key(ctx, a.Key); err != nil {
		return nil, "", err
	}
	return b.afterInput(ctx, c, nil)
}

func (b *Build) scroll(ctx context.Context, c *Call, a ScrollArgs) (any, string, error) {
	if a.Notches == 0 {
		return nil, "", refuse("notches must not be 0")
	}
	if _, err := b.guardInput(ctx, nil, ""); err != nil {
		return nil, "", err
	}
	if err := b.backend.Scroll(ctx, a.X, a.Y, a.Notches); err != nil {
		return nil, "", err
	}
	return b.afterInput(ctx, c, nil)
}

func (b *Build) drag(ctx context.Context, c *Call, a DragArgs) (any, string, error) {
	if a.X == a.X2 && a.Y == a.Y2 {
		return nil, "", refuse("a drag needs two different points; use click for one")
	}
	if _, err := b.guardInput(ctx, []image.Point{{X: a.X, Y: a.Y}, {X: a.X2, Y: a.Y2}}, ""); err != nil {
		return nil, "", err
	}
	if err := b.backend.Drag(ctx, a.X, a.Y, a.X2, a.Y2, a.MS); err != nil {
		return nil, "", err
	}
	return b.afterInput(ctx, c, nil)
}

func (b *Build) keyHold(ctx context.Context, c *Call, a HoldArgs) (any, string, error) {
	if _, err := b.guardInput(ctx, nil, ""); err != nil {
		return nil, "", err
	}
	if err := b.backend.KeyHold(ctx, a.Key, a.MS); err != nil {
		return nil, "", err
	}
	return b.afterInput(ctx, c, nil)
}

// runEvent is the part of an evidence event the model reads.
type runEvent struct {
	Kind  string `json:"kind"`
	Node  string `json:"node,omitempty"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Frame string `json:"frame,omitempty"`
	Info  string `json:"detail,omitempty"`
}

func (b *Build) runEntry(ctx context.Context, c *Call, a RunEntryArgs) (any, string, error) {
	if b.recipe == nil {
		return nil, "", refuse("there is no recipe yet")
	}
	if _, err := recipe.Load(b.S.RecipeDir); err != nil {
		return nil, "", refuse("recipe check fails: %v", err)
	}
	r := b.recipe
	if index(r)[a.Entry] == nil {
		return nil, "", refuse("no node %q", a.Entry)
	}
	inputs := inputNodes(r, a.Entry)
	if a.ObserveOnly && len(inputs) > 0 {
		var names []string
		for _, n := range inputs {
			names = append(names, n.Name+" ("+n.Action.Type+")")
		}
		return nil, "", refuse("observe_only, but the entry reaches input nodes: %s", strings.Join(names, ", "))
	}
	if !a.ObserveOnly {
		if err := b.inputAllowed(); err != nil {
			return nil, "", err
		}
		var open []string
		for _, n := range inputs {
			nodes, screens := gates(n)
			for _, g := range nodes {
				if !b.confirmed("node:" + g) {
					open = append(open, fmt.Sprintf("%s needs node %s confirmed", n.Name, g))
				}
			}
			for _, s := range screens {
				if !b.confirmed("screen:" + s) {
					open = append(open, fmt.Sprintf("%s needs screen %s classified", n.Name, s))
				}
			}
		}
		if len(open) > 0 {
			slices.Sort(open)
			return nil, "", refuse("observe before enabling input (test_node on a live frame of each, or a screenshot classified as each screen): %s", strings.Join(slices.Compact(open), "; "))
		}
	}
	if err := b.ensureLoaded(ctx); err != nil {
		return nil, "", err
	}
	before, err := b.backend.Capture(ctx)
	if err != nil {
		return nil, "", err
	}
	beforeInfo, from, err := b.addLive(ctx, before, "before run_entry "+a.Entry, c.Evidence())
	if err != nil {
		return nil, "", err
	}
	run, err := evidence.Open(filepath.Join(b.Dir, "runs"), r.Name, evidence.NewRunID(time.Now()))
	if err != nil {
		return nil, "", err
	}
	b.S.Runs = append(b.S.Runs, run.ID)
	rctx, cancel := context.WithTimeout(ctx, time.Duration(a.TimeoutS)*time.Second)
	out, runErr := b.backend.RunEntry(rctx, a.Entry, a.StopOnBlocker, run)
	cancel()
	if runErr != nil && out.Error == "" {
		out.Error = runErr.Error()
	}
	if errors.Is(runErr, context.DeadlineExceeded) && ctx.Err() == nil {
		out.Error = fmt.Sprintf("the entry's timeout (%ds) ran out: %v", a.TimeoutS, runErr)
	}
	werr := run.WriteJSON("run.json", map[string]any{"entry": a.Entry, "observe_only": a.ObserveOnly, "stop_on_blocker": a.StopOnBlocker, "from_screen": from, "report": out})
	if err := errors.Join(werr, run.Close()); err != nil {
		return nil, "", err
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	screens, events, frames := b.readRun(ctx, run.Dir, run.ID)
	for _, n := range out.Nodes {
		if n.Hit {
			b.confirmNode(n.Name, run.ID, "", out.Success && n.ActionOK)
		}
	}
	passed := out.Success && a.StopOnBlocker && from == r.Game.StartScreen
	if passed {
		b.S.Passes[a.Entry] = EntryPass{Run: run.ID, Digest: entryDigest(r, a.Entry), ObserveOnly: a.ObserveOnly, At: time.Now().UTC()}
	}
	outcome := "failed"
	if out.Success {
		outcome = "passed"
	}
	result := map[string]any{"run": run.ID, "outcome": outcome, "counts_for_done": passed, "from_screen": from, "before_image": beforeInfo.ID,
		"screens": screens, "failed_node": nullable(out.FailedNode), "failed_kind": nullable(out.FailedKind),
		"reason": nullable(firstNonEmpty(out.FailedText, out.Error)), "events": events, "frames": frames}
	summary := fmt.Sprintf("%s %s from %s, screens %s", run.ID, outcome, from, strings.Join(screens, ">"))
	if !out.Success {
		summary += fmt.Sprintf(", at %s: %s", out.FailedNode, shorten(firstNonEmpty(out.FailedText, out.Error), 80))
	}
	return result, summary, nil
}

// readRun reads a run's events: the classified screen sequence (with the
// screens confirmed), the last AliceLoop events and the judged frames,
// registered as image ids (at most 8, the last ones).
func (b *Build) readRun(ctx context.Context, dir, runID string) (screens []string, events []runEvent, frames []string) {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, nil, nil
	}
	defer f.Close()
	var framePaths []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e evidence.Event
		if json.Unmarshal(sc.Bytes(), &e) != nil || strings.HasPrefix(e.Kind, "maa.") {
			continue
		}
		if e.Kind == node.Screen {
			var d struct {
				Screen string `json:"screen"`
			}
			raw, _ := json.Marshal(e.Detail)
			if json.Unmarshal(raw, &d) == nil && d.Screen != "" {
				b.confirmScreen(d.Screen, runID, "")
				if len(screens) == 0 || screens[len(screens)-1] != d.Screen {
					screens = append(screens, d.Screen)
				}
			}
		}
		info, _ := json.Marshal(e.Detail)
		events = append(events, runEvent{Kind: e.Kind, Node: e.Node, OK: e.OK, Error: e.Error, Frame: e.Frame, Info: shorten(string(info), 240)})
		if e.Frame != "" {
			framePaths = append(framePaths, e.Frame)
		}
	}
	if len(events) > 20 {
		events = events[len(events)-20:]
	}
	if len(framePaths) > 8 {
		framePaths = framePaths[len(framePaths)-8:]
	}
	for _, p := range framePaths {
		if id, err := b.importFrame(ctx, dir, runID, p); err == nil {
			frames = append(frames, id+" "+p)
		}
	}
	return screens, events, frames
}

// importFrame registers a judged frame of a run as a live image.
func (b *Build) importFrame(_ context.Context, dir, runID, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(clean) {
		return "", fmt.Errorf("frame path %q leaves the run", rel)
	}
	fh, err := os.Open(filepath.Join(dir, clean))
	if err != nil {
		return "", err
	}
	defer fh.Close()
	img, err := png.Decode(fh)
	if err != nil {
		return "", err
	}
	info, err := b.images.add(img, "run:"+runID+"/"+filepath.ToSlash(clean), true)
	if err != nil {
		return "", err
	}
	remember(b.S.Measurements.Sizes, sizeKey(info.Width, info.Height), info.ID)
	return info.ID, nil
}

func (b *Build) readEvidence(ctx context.Context, _ *Call, a EvidenceArgs) (any, string, error) {
	dir, err := b.runDir(a.Run)
	if err != nil {
		return nil, "", refuse("%v", err)
	}
	switch a.Part {
	case "summary":
		raw, err := os.ReadFile(filepath.Join(dir, "run.json"))
		if err != nil {
			return nil, "", err
		}
		return json.RawMessage(raw), "run.json", nil
	case "frame":
		id, err := b.importFrame(ctx, dir, a.Run, deref(a.Frame))
		if err != nil {
			return nil, "", refuse("%v", err)
		}
		b.showImage(id, nil)
		return map[string]any{"image": id}, id, nil
	case "task":
		raw, err := os.ReadFile(filepath.Join(dir, "task.json"))
		if err != nil {
			return nil, "", refuse("no task.json: %v", err)
		}
		var task struct {
			Nodes []json.RawMessage `json:"nodes"`
		}
		_ = json.Unmarshal(raw, &task)
		page := window(task.Nodes, a.Offset, a.Limit)
		lines := make([]string, len(page))
		for i, n := range page {
			lines[i] = shorten(string(n), 400)
		}
		return map[string]any{"total": len(task.Nodes), "nodes": lines}, fmt.Sprintf("%d of %d nodes", len(lines), len(task.Nodes)), nil
	default:
		f, err := os.Open(filepath.Join(dir, "events.jsonl"))
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		var lines []string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			var e evidence.Event
			if json.Unmarshal(sc.Bytes(), &e) != nil || (a.Node != nil && e.Node != *a.Node) {
				continue
			}
			lines = append(lines, shorten(sc.Text(), 400))
		}
		page := window(lines, a.Offset, a.Limit)
		return map[string]any{"total": len(lines), "events": page}, fmt.Sprintf("%d of %d events", len(page), len(lines)), nil
	}
}

// runDir finds a run's evidence directory: a run of this session (the
// recipe's name at the time of the run names its parent), or an evidence
// id of an attached run (importedDir).
func (b *Build) runDir(id string) (string, error) {
	if !slices.Contains(b.S.Runs, id) {
		return b.importedDir(id)
	}
	matches, err := filepath.Glob(filepath.Join(b.Dir, "runs", "*", id))
	if err != nil || len(matches) != 1 {
		return "", fmt.Errorf("evidence of run %s not found", id)
	}
	return matches[0], nil
}

func window[T any](list []T, offset, limit int) []T {
	if limit <= 0 {
		limit = 20
	}
	if offset >= len(list) {
		return nil
	}
	return list[offset:min(len(list), offset+limit)]
}
