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
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/rehearse"
)

const shadowUsage = "usage: aliceloop shadow RECIPE_DIR --window TITLE [--every 0.2] [--seconds N] [--save-every 1] [--node NAME] [--out DIR] [--stop-key F8]"

// shadowCommand runs a recipe beside the player without sending any input
// (docs/state-design.md §10.2): every frame of the game window updates the
// recipe's state and goes to its dispatch, which records what state it
// would take and what it would do. The output is a rehearsal's
// (decisions.jsonl with the state's readings and facts, report.md, the
// state report), so the same tools read it; frames are saved every
// --save-every seconds. Run `aliceloop record` beside it to keep the
// player's own inputs on the same wall clock (meta.json's start).
func shadowCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("shadow", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	every := fs.Float64("every", 0.2, "seconds between frames (at least the time a frame takes)")
	seconds := fs.Float64("seconds", 600, "stop after this many seconds")
	saveEvery := fs.Float64("save-every", 1, "save a frame every this many seconds (0: none)")
	nodeName := fs.String("node", "", "the recipe's dispatch node (default: its entry)")
	out := fs.String("out", "", "output directory (default ~/.aliceloop/runs/shadow/TIME)")
	stopKey := fs.String("stop-key", "F8", "key that stops the run")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *window == "" || *every <= 0 || *seconds <= 0 || *saveEvery < 0 {
		return errors.New(shadowUsage)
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
	if *out == "" {
		*out = filepath.Join(config.HomeDir(), "runs", "shadow", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(filepath.Join(*out, "frames"), 0o755); err != nil {
		return err
	}
	size := image.Pt(0, 0)
	if len(loaded.ClientSize) == 2 {
		size = image.Pt(loaded.ClientSize[0], loaded.ClientSize[1])
	}
	src, err := newWindowSource(ctx, *window, time.Duration(*every*float64(time.Second)))
	if err != nil {
		return err
	}
	defer src.Close()
	first, _, _, err := src.Next(ctx)
	if err != nil {
		return err
	}
	if first, err = fitFrame(first, size, "the game window"); err != nil {
		return err
	}
	// the recipe reads the wall clock, as a run's would
	test, observe, closeBackend, err := rehearsalBackend(ctx, c, pos[0], first, time.Now)
	if err != nil {
		return err
	}
	defer closeBackend()
	start := time.Now()
	meta := map[string]any{"recipe": loaded.Name, "dir": pos[0], "window": *window, "dispatch": dispatch, "every": *every,
		"start": start.Format(time.RFC3339Nano), "start_unix": float64(start.UnixNano()) / 1e9}
	if raw, err := json.MarshalIndent(meta, "", " "); err == nil {
		_ = os.WriteFile(filepath.Join(*out, "meta.json"), raw, 0o644)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(*seconds*float64(time.Second)))
	defer cancel()
	fmt.Fprintf(stdout, "shadowing %s on %s: no input is sent; dispatch %s with %d states; output %s; %s stops\n",
		loaded.Name, *window, dispatch, len(plan.Candidates), *out, *stopKey)
	stop := func() bool { return win32.KeyPressed(*stopKey) }
	decisions, err := shadowLoop(ctx, plan, src, size, test, observe, start, *saveEvery, *out, stop, stdout)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return err
	}
	sum := rehearse.Summarize(decisions, nil, 0)
	if raw, err := json.MarshalIndent(sum, "", " "); err == nil {
		_ = os.WriteFile(filepath.Join(*out, "summary.json"), raw, 0o644)
	}
	if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(sum.Markdown(fmt.Sprintf("%s beside the player on %s", loaded.Name, *window))), 0o644); err != nil {
		return err
	}
	path, err := writeStateReport(*out, decisions)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\n%d frames in %.0f s; the recipe took %.0f ms a frame at the median\nreport: %s\n", sum.Frames, time.Since(start).Seconds(),
		sum.MSPerFrame, filepath.Join(*out, "report.md"))
	if path != "" {
		fmt.Fprintf(stdout, "state: %s\n", path)
	}
	return nil
}

// frameSource gives the next frame of the game (a window source).
type frameSource interface {
	Next(ctx context.Context) (image.Image, float64, string, error)
}

// shadowLoop decides frames from src until ctx ends or stop says so,
// writing every decision as it comes.
func shadowLoop(ctx context.Context, plan rehearse.Plan, src frameSource, size image.Point, test rehearse.Tester, observe stateObserver,
	start time.Time, saveEvery float64, out string, stop func() bool, stdout io.Writer) ([]rehearse.Decision, error) {
	f, err := os.Create(filepath.Join(out, "decisions.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	enc := json.NewEncoder(w)
	var decisions []rehearse.Decision
	var lastSave, lastPrint time.Time
	last := ""
	for ctx.Err() == nil && !stop() {
		raw, _, _, err := src.Next(ctx)
		if err != nil {
			return decisions, err
		}
		img, err := fitFrame(raw, size, "the game window")
		if err != nil {
			return decisions, err
		}
		at := time.Now()
		fr := rehearse.Frame{T: at.Sub(start).Seconds()}
		if saveEvery > 0 && at.Sub(lastSave).Seconds() >= saveEvery {
			lastSave = at
			fr.Path = filepath.Join(out, "frames", fmt.Sprintf("%08.2f.jpg", fr.T))
			saveJPEG(fr.Path, img)
		}
		var st rehearse.Decision
		if err := observe(ctx, img, &st); err != nil {
			return decisions, err
		}
		d, err := plan.Decide(ctx, fr, img, test)
		if err != nil {
			return decisions, err
		}
		d.Facts, d.Readings, d.Rejected = st.Facts, st.Readings, st.Rejected
		decisions = append(decisions, d)
		if err := enc.Encode(d); err != nil {
			return decisions, err
		}
		if d.State != last || at.Sub(lastPrint) >= 2*time.Second {
			last, lastPrint = d.State, at
			w.Flush()
			fmt.Fprintf(stdout, "%7.1fs %-18s %s\n", d.T, orNone(d.State), facts(d.Facts))
		}
	}
	return decisions, ctx.Err()
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// facts writes the known fields in name order, short.
func facts(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		if len([]rune(v)) > 24 {
			v = string([]rune(v)[:24]) + "…"
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, " ")
}
