package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"
	"golang.org/x/image/draw"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/rehearse"
	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
)

const rehearseUsage = "usage: aliceloop rehearse RECIPE_DIR (--video FILE [--from S] [--to S] | --frames DIR | --decisions RUN) [--every S] [--node NAME] " +
	"[--judge [--threshold N] [--judge-every S] [--max-judged N] [--notes FILE] [--budget-usd N]] [--baseline RUN] [--out DIR]\n" +
	"  gives every sampled frame of a video to the recipe's dispatch node and writes down the state it takes and what that does;\n" +
	"  --judge then has the configured model score a batch of those decisions against the frames, and the frames scored under\n" +
	"  --threshold are the findings to fix. --baseline RUN (an earlier rehearsal's directory) reuses its verdicts for the\n" +
	"  decisions that did not change and compares the scores. --decisions RUN judges an earlier rehearsal's decisions again\n" +
	"  without deciding (another judge, more frames); the recipe should be the one that decided them. No game, and no input\n" +
	"  is sent anywhere."

// rehearseCommand runs a recipe against a video's frames (pkg/rehearse).
func rehearseCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("rehearse", flag.ContinueOnError)
	video := fs.String("video", "", "video file to sample frames from (needs ffmpeg)")
	from := fs.Float64("from", 0, "start in the video, seconds")
	to := fs.Float64("to", 0, "end in the video, seconds (0: its end)")
	framesDir := fs.String("frames", "", "directory of frames already extracted (JPEG or PNG, in name order), instead of --video")
	every := fs.Float64("every", 2, "seconds between sampled frames")
	nodeName := fs.String("node", "", "the recipe's dispatch node (default: its entry)")
	judge := fs.Bool("judge", false, "have the configured model score the decisions")
	threshold := fs.Int("threshold", 6, "a judged frame scored under this (0-10) is a finding")
	judgeEvery := fs.Float64("judge-every", 10, "judge an unchanged decision again after this many video seconds")
	maxJudged := fs.Int("max-judged", 80, "judge at most this many frames")
	notes := fs.String("notes", "", "text file of context for the judge (the quest's steps, a state table)")
	budget := fs.Float64("budget-usd", 2, "the judge's spend cap for this rehearsal (an API endpoint; a coding agent is not priced)")
	decided := fs.String("decisions", "", "an earlier rehearsal's directory: judge its decisions again instead of deciding")
	baseline := fs.String("baseline", "", "an earlier rehearsal's directory: reuse its verdicts for unchanged decisions and compare")
	out := fs.String("out", "", "output directory (default ~/.aliceloop/runs/rehearse/TIME)")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	sources := 0
	for _, s := range []string{*video, *framesDir, *decided} {
		if s != "" {
			sources++
		}
	}
	if len(pos) != 1 || sources != 1 || !(*every > 0) || *threshold < 0 || *threshold > 10 {
		return errors.New(rehearseUsage)
	}
	loaded, err := recipe.Load(pos[0])
	if err != nil {
		return err
	}
	plan, err := rehearse.NewPlan(loaded.Recipe, *nodeName)
	if err != nil {
		return err
	}
	if *out == "" {
		*out = filepath.Join(config.HomeDir(), "runs", "rehearse", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	var decisions []rehearse.Decision
	if *decided != "" {
		// Judging an earlier rehearsal again (another judge, more frames)
		// takes its decisions as they are: deciding 2000 frames anew costs
		// an hour and, for the same recipe and frames, decides the same.
		if err := readJSONL(filepath.Join(*decided, "decisions.jsonl"), &decisions); err != nil {
			return fmt.Errorf("decisions: %w", err)
		}
		if len(decisions) == 0 {
			return rehearse.ErrNoFrames
		}
		if err := writeJSONL(filepath.Join(*out, "decisions.jsonl"), decisions); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "judging the %d decisions of %s again; dispatch %s with %d states; output %s\n",
			len(decisions), *decided, plan.Dispatch, len(plan.Candidates), *out)
	} else if decisions, err = decideFrames(ctx, c, pos[0], loaded, plan, *video, *framesDir, *from, *to, *every, *out, stdout); err != nil {
		return err
	}

	var scores []rehearse.Score
	var judgeErr error
	var before *rehearsal
	if *baseline != "" {
		if before, err = readRehearsal(*baseline); err != nil {
			return fmt.Errorf("baseline: %w", err)
		}
	}
	if *judge {
		model, err := maabackend.Model(c)
		if err != nil {
			return fmt.Errorf("the judge needs a model: %w", err)
		}
		guard, err := spend.Open(filepath.Join(*out, "spend.json"), *budget, maabackend.Rates(c)...)
		if err != nil {
			return err
		}
		o := rehearse.JudgeOptions{Model: model, Plan: plan, Game: loaded.Game.Title, Task: entryTask(loaded.Recipe, plan.Dispatch),
			Every: *judgeEvery, Max: *maxJudged,
			Progress: func(done, total int) { fmt.Fprintf(stdout, "judged %d of %d frames\n", done, total) }}
		if *notes != "" {
			raw, err := os.ReadFile(*notes)
			if err != nil {
				return err
			}
			o.Notes = string(raw)
			if len(o.Notes) > 20000 {
				o.Notes = o.Notes[:20000]
			}
		}
		if before != nil {
			o.Baseline = before.verdicts()
		}
		fmt.Fprintf(stdout, "judging with %s: %d frames picked\n", model.Name(), len(rehearse.Pick(decisions, *judgeEvery, *maxJudged)))
		// A judge that stops part way (a quota, the spend cap) still leaves
		// its scores, the summary and the report.
		scores, judgeErr = rehearse.Judge(transport.WithSpendGuard(ctx, guard), decisions, o)
		if werr := writeJSONL(filepath.Join(*out, "scores.jsonl"), scores); werr != nil {
			return werr
		}
	}
	sum := rehearse.Summarize(decisions, scores, *threshold)
	if judgeErr != nil {
		sum.JudgeError = judgeErr.Error()
	}
	if before != nil {
		sum.Compare(before.Summary, decisions, before.Decisions)
	}
	raw, _ := json.MarshalIndent(sum, "", " ")
	if err := os.WriteFile(filepath.Join(*out, "summary.json"), raw, 0o644); err != nil {
		return err
	}
	report := sum.Markdown(fmt.Sprintf("%s on %s", loaded.Name, rehearsalSource(*video, *framesDir, *decided)))
	if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(report), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\n%d frames; the recipe took %.0f ms a frame at the median; no state matched on %d\n", sum.Frames, sum.MSPerFrame, sum.Unmatched)
	for _, st := range sum.States {
		name := st.State
		if name == "" {
			name = "(no state matched)"
		}
		fmt.Fprintf(stdout, "  %-28s %4d frames\n", name, st.Frames)
	}
	fmt.Fprintf(stdout, "report: %s\n", filepath.Join(*out, "report.md"))
	if path, err := writeStateReport(*out, decisions); err != nil {
		return err
	} else if path != "" {
		fmt.Fprintf(stdout, "state: %s\n", path)
	}
	if !*judge {
		fmt.Fprintln(stdout, "not judged: add --judge to have the configured model score these decisions")
		return nil
	}
	if judgeErr != nil {
		return fmt.Errorf("judging stopped after %d frames (the report has them): %w", sum.Judged, judgeErr)
	}
	fmt.Fprintf(stdout, "judged %d frames (%d reused): mean %.1f of 10, %d under the threshold of %d\n", sum.Judged, sum.Reused, sum.Mean, sum.Low, sum.Threshold)
	if bl := sum.Baseline; bl != nil {
		fmt.Fprintf(stdout, "against the baseline: mean %.1f -> %.1f, under the threshold %d -> %d, %d frames decided otherwise\n",
			bl.Mean, sum.Mean, bl.Low, sum.Low, bl.Changed)
	}
	if !sum.Pass {
		return fmt.Errorf("the rehearsal needs work: %d judged frames scored under %d (see the report's findings)", sum.Low, sum.Threshold)
	}
	return nil
}

// decideFrames samples the video (or lists the frames) and has the recipe's
// dispatch decide on each frame, writing decisions.jsonl under out.
func decideFrames(ctx context.Context, c config.Config, dir string, loaded *recipe.Loaded, plan rehearse.Plan,
	video, framesDir string, from, to, every float64, out string, stdout io.Writer) ([]rehearse.Decision, error) {
	var frames []rehearse.Frame
	var err error
	if video != "" {
		frames, err = extractFrames(ctx, video, from, to, every, filepath.Join(out, "frames"))
	} else {
		frames, err = listFrames(framesDir, from, every)
	}
	if err != nil {
		return nil, err
	}
	if len(frames) == 0 {
		return nil, rehearse.ErrNoFrames
	}
	fmt.Fprintf(stdout, "rehearsing %s (%s) on %d frames, one every %g s; dispatch %s with %d states; output %s\n",
		loaded.Name, loaded.Game.Title, len(frames), every, plan.Dispatch, len(plan.Candidates), out)
	size := image.Pt(0, 0)
	if len(loaded.ClientSize) == 2 {
		size = image.Pt(loaded.ClientSize[0], loaded.ClientSize[1])
	}
	clock := &videoClock{}
	first, err := loadFrame(frames[0].Path, size)
	if err != nil {
		return nil, err
	}
	test, observe, closeBackend, err := rehearsalBackend(ctx, c, dir, first, clock.Now)
	if err != nil {
		return nil, err
	}
	defer closeBackend()
	return decideAll(ctx, plan, frames, size, test, observe, clock, filepath.Join(out, "decisions.jsonl"), stdout)
}

func rehearsalSource(video, frames, decided string) string {
	switch {
	case video != "":
		return filepath.Base(video)
	case decided != "":
		return "the decisions of " + decided
	}
	return frames
}

// entryTask is the description of the entry the dispatch node belongs to.
func entryTask(r recipe.Recipe, dispatch string) string {
	for _, e := range r.Entries {
		if e.Name == dispatch || len(r.Entries) == 1 {
			return e.Description
		}
	}
	return ""
}

// extractFrames samples the video with ffmpeg: one frame every seconds
// from from to to, at the video's own size, into dir.
func extractFrames(ctx context.Context, video string, from, to, every float64, dir string) ([]rehearse.Frame, error) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, errors.New("rehearse: ffmpeg is not on PATH (it samples the video's frames); or give --frames DIR")
	}
	if _, err := os.Stat(video); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-y", "-ss", fmt.Sprintf("%.3f", from)}
	if to > from {
		args = append(args, "-t", fmt.Sprintf("%.3f", to-from))
	}
	args = append(args, "-i", video, "-vf", fmt.Sprintf("fps=1/%g", every), "-q:v", "2", filepath.Join(dir, "%06d.jpg"))
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if outp, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(outp)))
	}
	return listFrames(dir, from, every)
}

// listFrames are a directory's images in name order, the n-th at from plus
// n times every.
func listFrames(dir string, from, every float64) ([]rehearse.Frame, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".jpg", ".jpeg", ".png":
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	out := make([]rehearse.Frame, len(names))
	for i, n := range names {
		out[i] = rehearse.Frame{T: math.Round((from+float64(i)*every)*1000) / 1000, Path: filepath.Join(dir, n)}
	}
	return out, nil
}

// loadFrame decodes a frame at the recipe's client size: a video of
// another size with the same shape is scaled, as the recipe's boxes are
// pixels of its client.
func loadFrame(path string, size image.Point) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return fitFrame(img, size, path)
}

// fitFrame scales img to the recipe's client size; name says which frame
// in an error.
func fitFrame(img image.Image, size image.Point, name string) (image.Image, error) {
	b := img.Bounds()
	if size == (image.Point{}) || b.Size() == size {
		return img, nil
	}
	if math.Abs(float64(b.Dx())/float64(b.Dy())-float64(size.X)/float64(size.Y)) > 0.01 {
		return nil, fmt.Errorf("%s is %dx%d, not the shape of the recipe's %dx%d client", name, b.Dx(), b.Dy(), size.X, size.Y)
	}
	dst := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst, nil
}

// videoClock is the time the recipe reads during a rehearsal: the video
// time of the frame under test, from a fixed origin. A window such as
// Hp.Falling's 5 s then spans 5 s of video, not the second or so the
// pipeline takes on a frame (which made it span six frames, 12 s of video
// at --every 2, and compare health across a fight and a menu).
type videoClock struct{ ms atomic.Int64 }

var videoEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func (c *videoClock) Set(t float64) { c.ms.Store(int64(t * 1000)) }
func (c *videoClock) Now() time.Time {
	return videoEpoch.Add(time.Duration(c.ms.Load()) * time.Millisecond)
}

// stillDriver is a rehearsal's target: the frame it is shown, and no
// input. The recipe's nodes run on frames handed to them, so the driver
// only gives Maa a controller to hold.
type stillDriver struct{ img image.Image }

func (d *stillDriver) Name() string                  { return "rehearsal" }
func (d *stillDriver) Connect(context.Context) error { return nil }
func (d *stillDriver) Screencap(context.Context) (image.Image, []byte, error) {
	return d.img, nil, nil
}
func (d *stillDriver) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return "", nil, errors.New("a rehearsal's driver has no OCR of its own")
}
func (d *stillDriver) Tap(context.Context, int, int) error                  { return errRehearsalInput }
func (d *stillDriver) Swipe(context.Context, int, int, int, int, int) error { return errRehearsalInput }
func (d *stillDriver) KeyTap(context.Context, string) error                 { return errRehearsalInput }
func (d *stillDriver) KeyHold(context.Context, string, int) error           { return errRehearsalInput }
func (d *stillDriver) MouseMoveRel(context.Context, int, int) error         { return errRehearsalInput }
func (d *stillDriver) Close() error                                         { return nil }

var errRehearsalInput = errors.New("a rehearsal sends no input")

// stateObserver updates the recipe's state from a frame and tells the
// decision what it read and knows (nothing without a state block).
type stateObserver func(ctx context.Context, img image.Image, d *rehearse.Decision) error

// rehearsalBackend loads the recipe into Maa on a controller that shows
// the first frame, and returns the tester of its nodes and the observer of
// its state.
func rehearsalBackend(ctx context.Context, c config.Config, dir string, img image.Image, now func() time.Time) (rehearse.Tester, stateObserver, func(), error) {
	rt := maaext.Runtime{RuntimeDir: c.RuntimeDir, LibraryPath: c.MAALibPath, ResourcePath: c.MAAResourcePath}
	if err := rt.Load(); err != nil {
		return nil, nil, nil, fmt.Errorf("a rehearsal reads the frames with the recipe's own Maa pipeline: %w (aliceloop runtime install)", err)
	}
	backend := &maabackend.Backend{Runtime: rt, Clock: now, NewController: func(ctx context.Context, _ string) (maa.CustomController, *maa.Controller, error) {
		return &maaext.DriverController{Driver: &stillDriver{img: img}, Ctx: ctx}, nil, nil
	}}
	if _, err := backend.Connect(ctx, "rehearsal"); err != nil {
		return nil, nil, nil, err
	}
	if err := backend.Reload(ctx, dir); err != nil {
		backend.Close()
		return nil, nil, nil, err
	}
	test := func(ctx context.Context, img image.Image, names []string) ([]rehearse.Result, error) {
		rs, err := backend.TestDispatch(ctx, img, names)
		if err != nil {
			return nil, err
		}
		out := make([]rehearse.Result, len(rs))
		for i, r := range rs {
			out[i] = rehearse.Result{Node: r.Node, Hit: r.Hit, Error: r.Error}
		}
		return out, nil
	}
	observe := func(ctx context.Context, img image.Image, d *rehearse.Decision) error {
		fr, snap, ok, err := backend.UpdateState(ctx, img)
		if err != nil || !ok {
			return err
		}
		d.Facts = map[string]string{}
		for name, fv := range snap {
			if fv.Known {
				d.Facts[name] = fv.Value
			}
		}
		d.Readings, d.Rejected = fr.Readings, fr.Rejected
		return nil
	}
	return test, observe, func() { backend.Close() }, nil
}

// decideAll gives every frame to the dispatch and writes the decisions as
// they come.
func decideAll(ctx context.Context, plan rehearse.Plan, frames []rehearse.Frame, size image.Point, test rehearse.Tester, observe stateObserver, clock *videoClock, path string, stdout io.Writer) ([]rehearse.Decision, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	enc := json.NewEncoder(w)
	var out []rehearse.Decision
	start, last := time.Now(), time.Now()
	for i, fr := range frames {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		img, err := loadFrame(fr.Path, size)
		if err != nil {
			return out, err
		}
		clock.Set(fr.T)
		// the state first, as a run's dispatch updates it on the frame
		// before its candidates judge it
		var st rehearse.Decision
		if observe != nil {
			if err := observe(ctx, img, &st); err != nil {
				return out, err
			}
		}
		d, err := plan.Decide(ctx, fr, img, test)
		if err != nil {
			return out, err
		}
		d.Facts, d.Readings, d.Rejected = st.Facts, st.Readings, st.Rejected
		out = append(out, d)
		if err := enc.Encode(d); err != nil {
			return out, err
		}
		if time.Since(last) > 10*time.Second || i == len(frames)-1 {
			last = time.Now()
			w.Flush()
			fmt.Fprintf(stdout, "decided %d of %d frames (%.0f s)\n", i+1, len(frames), time.Since(start).Seconds())
		}
	}
	return out, nil
}

// rehearsal is an earlier rehearsal's directory, read back.
type rehearsal struct {
	Decisions []rehearse.Decision
	Scores    []rehearse.Score
	Summary   rehearse.Summary
}

func readRehearsal(dir string) (*rehearsal, error) {
	r := &rehearsal{}
	if err := readJSONL(filepath.Join(dir, "decisions.jsonl"), &r.Decisions); err != nil {
		return nil, err
	}
	if err := readJSONL(filepath.Join(dir, "scores.jsonl"), &r.Scores); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "summary.json"))
	if err != nil {
		return nil, err
	}
	return r, json.Unmarshal(raw, &r.Summary)
}

// verdicts are the rehearsal's scores by the decision they judged.
func (r *rehearsal) verdicts() map[string]rehearse.Score {
	out := map[string]rehearse.Score{}
	for _, s := range r.Scores {
		out[rehearse.Decision{T: s.T, State: s.State, Action: s.Action}.Key()] = s
	}
	return out
}

func writeJSONL[T any](path string, rows []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return w.Flush()
}

func readJSONL[T any](path string, rows *[]T) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		if len(strings.TrimSpace(sc.Text())) == 0 {
			continue
		}
		var r T
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		*rows = append(*rows, r)
	}
	return sc.Err()
}
