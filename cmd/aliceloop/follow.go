package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"
)

const followUsage = "usage: aliceloop follow MAP (--window TITLE | --frames DIR | --replay RUN [--live LOG] | --simulate [--sim-...]) " +
	"--from S [--to S] [--swim FROM:TO]... [--blind FROM:TO]... " +
	"(--yaw-px N --pitch-px N | --game ID) [--invert-pitch] [--arm-ratio R] [--hold] [--sprint KEY [--sprint-s S] [--sprint-rest-s S]] [--fix-ms N] [--keep-frames] " +
	"[--hud FILE] [--hfov DEG] [--seconds N] [--stop-key F8]\n" +
	"  --game ID       take the gains, --hfov and the camera's arm not given here from the game's calibration profile " +
	"(aliceloop calibrate --save ID)\n" +
	"  --replay RUN    score the estimate on a recorded run (~/.aliceloop/runs/follow/TIME): no game, no model service; " +
	"the run's run.json supplies the flags it was started with\n" +
	"  --simulate      walk the leg in a simulated game on the map's route: --sim-pace, --sim-gain-error, --sim-arm, " +
	"--sim-fix-ms, --sim-blind FROM:TO, --sim-wrong N, --sim-offset, --sim-yaw, --sim-seed, --sim-record DIR"

// spans is a repeatable FROM:TO flag of route stretches swum.
type spans []follow.Span

func (s *spans) String() string { return fmt.Sprint(*s) }
func (s *spans) Set(v string) error {
	a, b, ok := strings.Cut(v, ":")
	from, err1 := strconv.ParseFloat(a, 64)
	to, err2 := strconv.ParseFloat(b, 64)
	if !ok || err1 != nil || err2 != nil || to <= from {
		return fmt.Errorf("want FROM:TO in route seconds, got %q", v)
	}
	*s = append(*s, follow.Span{From: from, To: to, Mode: follow.Swim})
	return nil
}

// followRow is one line of a follow timeline: a fix or a control tick.
type followRow struct {
	Kind string    `json:"kind"`
	At   time.Time `json:"at"`
	T    float64   `json:"t"`
	// a fix
	State   string  `json:"state,omitempty"`
	Inliers int     `json:"inliers,omitempty"`
	Yaw     float64 `json:"yaw,omitempty"`
	Pitch   float64 `json:"pitch,omitempty"`
	RouteT  float64 `json:"route_t,omitempty"`
	MS      float64 `json:"ms,omitempty"`
	// the fix's camera centre and view axis, in the map's frame
	Pos  []float64 `json:"pos,omitempty"`
	View []float64 `json:"view,omitempty"`
	// a tick
	*follow.Status
	DX      int    `json:"dx,omitempty"`
	DY      int    `json:"dy,omitempty"`
	Forward bool   `json:"forward,omitempty"`
	Note    string `json:"note,omitempty"`
}

// followCommand repeats a stretch of a route map's walkthrough in the game
// window: the view the author had at each point, a moment ahead, with the
// forward key down (pkg/follow). With --frames it replays recorded frames
// instead and compares the view it would ask for with the recorded one,
// sending no input. --replay and --simulate test the follower without the
// game or the model service (follow_replay.go).
func followCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("follow", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	frames := fs.String("frames", "", "directory of recorded frames to replay without input")
	framesFPS := fs.Float64("frames-fps", 10, "the frames' rate")
	replay := fs.String("replay", "", "directory of a recorded follow run to score the estimate on")
	liveLog := fs.String("live", "", "with --replay: the map's live log of that run, for a timeline whose fixes have no pose")
	simulate := fs.Bool("simulate", false, "walk the leg in a simulated game on the map's route")
	sim := simFlags{pace: fs.Float64("sim-pace", 1, "simulated actor's speed over the author's"),
		gainError: fs.Float64("sim-gain-error", 0, "how far the simulated game's mouse gains are off the given ones (0.2: a fifth)"),
		arm:       fs.Float64("sim-arm", 0, "map units the simulated camera hangs behind the actor (default: as far as the author's did there)"),
		offset:    fs.Float64("sim-offset", 0, "map units the simulated actor starts beside the route"),
		yaw:       fs.Float64("sim-yaw", 0, "degrees the simulated view starts off the author's"),
		fixMS:     fs.Int("sim-fix-ms", 0, "milliseconds between the simulated map's fixes (default 195)"),
		wrong:     fs.Int("sim-wrong", 0, "one simulated fix in so many is a wrong one (0: none)"),
		seed:      fs.Int64("sim-seed", 1, "seed of the simulated noise"),
		record:    fs.String("sim-record", "", "write the simulated run to this directory as a follow run, to replay")}
	fs.Var(&sim.blind, "sim-blind", "FROM:TO stretch of the route where the simulated map places nothing (repeatable)")
	from := fs.Float64("from", 0, "route time to start from (source-video seconds)")
	to := fs.Float64("to", 0, "route time to stop at (0: the end)")
	var swim, blind spans
	fs.Var(&swim, "swim", "FROM:TO stretch of the route swum (repeatable); the rest is walked")
	fs.Var(&blind, "blind", "FROM:TO stretch of the route where fixes are not believed (repeatable): the map's check.json lists them")
	fixMS := fs.Int("fix-ms", 0, "least milliseconds between two frames given to the localizer (0: as fast as it answers)")
	keepFrames := fs.Bool("keep-frames", false, "save every frame given to the localizer, not one every two seconds (for replays)")
	yawPx := fs.Float64("yaw-px", 0, "mouse pixels per degree of yaw (calibrate)")
	pitchPx := fs.Float64("pitch-px", 0, "mouse pixels per degree of pitch (calibrate)")
	invert := fs.Bool("invert-pitch", false, "the game inverts the mouse's pitch")
	hold := fs.Bool("hold", false, "align the view in place, without moving")
	adapt := fs.Bool("adapt", true, "refine the gains from the turns each fix measures")
	lookahead := fs.Float64("lookahead", 0, "map units of path ahead to take the view from (default 1.5)")
	pitchOffset := fs.Float64("pitch-offset", 0, "degrees added to the author's pitch")
	game := fs.String("game", "", "game id whose calibration profile gives the gains, --hfov and the camera's arm not given here (aliceloop calibrate --save)")
	armRatio := fs.Float64("arm-ratio", 0, "the player's camera arm over the author's (default: measured from the run's own fixes, starting at 1)")
	hud := fs.String("hud", "", "JSON file of HUD boxes (as for locate)")
	hfov := fs.Float64("hfov", 0, "the live camera's horizontal field of view")
	seconds := fs.Float64("seconds", 180, "stop after this long")
	stopKey := fs.String("stop-key", "F8", "key that stops the run at once")
	forwardKey := fs.String("forward", "W", "forward key")
	sprintKey := fs.String("sprint", "", "sprint key held with forward on straight stretches (empty: never sprint)")
	sprintS := fs.Float64("sprint-s", 4, "seconds of sprint a full stamina lasts")
	sprintRest := fs.Float64("sprint-rest-s", 6, "seconds an empty stamina takes to refill")
	server := fs.String("server", "", "a running model service's URL instead of starting one")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	modes := 0
	for _, on := range []bool{*window != "", *frames != "", *replay != "", *simulate} {
		if on {
			modes++
		}
	}
	if len(pos) != 1 || modes != 1 {
		return errors.New(followUsage)
	}
	if *frames != "" && *yawPx == 0 {
		*yawPx, *pitchPx = 4, 4 // a replay sends nothing; any gain will do
	}
	dir := mapDir(pos[0])
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	var prof calib.Profile
	if *game != "" {
		p, ok, err := calib.Load("", *game)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("follow: no calibration profile for %s: aliceloop calibrate MAP ... --save %s", *game, *game)
		}
		prof = p
		fromProfile(given, yawPx, prof.YawPxPerDegree, "yaw-px")
		fromProfile(given, pitchPx, prof.PitchPxPerDegree, "pitch-px")
		fromProfile(given, hfov, prof.HFOVDeg, "hfov")
		if !given["invert-pitch"] && prof.YawPxPerDegree > 0 {
			*invert = prof.InvertPitch
		}
	}
	info := followRunInfo{Map: pos[0], From: *from, To: *to, YawPx: *yawPx, PitchPx: *pitchPx, InvertPitch: *invert, Lookahead: *lookahead,
		PitchOffset: *pitchOffset, ArmRatio: *armRatio, Adapt: *adapt, Sprint: *sprintKey, SprintS: *sprintS, SprintRestS: *sprintRest, HFOV: *hfov, FixMS: *fixMS}
	for _, s := range swim {
		info.Swim = append(info.Swim, [2]float64{s.From, s.To})
	}
	for _, b := range blind {
		info.Blind = append(info.Blind, [2]float64{b.From, b.To})
	}
	if *replay != "" {
		// the run's own settings, where the command line gives none
		if rec, ok, err := readRunInfo(*replay); err != nil {
			return err
		} else if ok {
			info = mergeRunInfo(rec, info, given)
		} else if *yawPx == 0 || *pitchPx == 0 {
			return fmt.Errorf("%s has no run.json (a run from before 2026-11-10): give the run's --from, --swim, --blind, --yaw-px and --pitch-px", *replay)
		}
	}
	route, err := map3d.LoadRoute(dir)
	if err != nil {
		return err
	}
	track, err := follow.NewTrack(route, info.spans(), 0.25)
	if err != nil {
		return err
	}
	if a, author := prof.Arm(filepath.Base(dir)), track.Arm(info.From, info.To); a > 0 && author > 0 && info.ArmRatio == 0 && info.ArmStart == 0 {
		info.ArmStart = a / author // the profile's arm, over the author's on this leg
	}
	switch {
	case *replay != "":
		live := *liveLog
		if live == "" {
			live = info.Live
		}
		rec, err := loadRecord(*replay, live)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "replaying %s on %s from %.1f\n", *replay, dir, info.From)
		return followScore(track, info, rec, stdout)
	case *simulate:
		fmt.Fprintf(stdout, "simulating %s from %.1f to %.1f\n", dir, info.From, track.End())
		return followSimulate(track, info, sim.options(), *sim.record, stdout)
	}
	f, err := follow.New(track, info.gains(), info.params(*hold))
	if err != nil {
		return err
	}
	cfg := map3d.Config{HFOVDeg: *hfov}
	if *hud != "" {
		if cfg.HUD, err = readHUD(*hud); err != nil {
			return err
		}
	}
	out := filepath.Join(config.HomeDir(), "runs", "follow", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(filepath.Join(out, "frames"), 0o755); err != nil {
		return err
	}
	client, stop, err := locateService(ctx, c, dir, *server, filepath.Join(out, "service.log"), stdout)
	if err != nil {
		return err
	}
	defer stop()
	if err := client.Configure(ctx, cfg); err != nil {
		return err
	}
	tl, err := newTimeline(out)
	if err != nil {
		return err
	}
	defer tl.close()
	live, err := map3d.OpenLiveLog(dir, "")
	if err != nil {
		return err
	}
	defer live.Close()
	info.Live = live.Path
	if err := writeRunInfo(out, info); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "following %s from %.1f to %.1f; timeline %s\n", dir, *from, track.End(), out)
	if *frames != "" {
		return followReplay(ctx, f, client, *frames, *framesFPS, tl, stdout)
	}
	run := followRun{f: f, client: client, tl: tl, live: live, stopKey: *stopKey, forward: *forwardKey, sprint: *sprintKey, out: out, stdout: stdout,
		fixInterval: time.Duration(*fixMS) * time.Millisecond, keepFrames: *keepFrames}
	return run.window(ctx, *window, time.Duration(*seconds*float64(time.Second)))
}

type followRun struct {
	f       *follow.Follower
	client  *map3d.Client
	tl      *timeline
	live    *map3d.LiveLog
	stopKey string
	forward string
	sprint  string
	out     string
	stdout  io.Writer
	// fixInterval is the least time between two fixes; keepFrames saves
	// every frame localized.
	fixInterval time.Duration
	keepFrames  bool
}

// winFollowIO is a run's game: the window's own driver and the model
// service.
type winFollowIO struct {
	d      *win32.Driver
	client *map3d.Client
}

func (w winFollowIO) Capture(ctx context.Context) (image.Image, error) { return w.d.CaptureRaw(ctx) }
func (w winFollowIO) Locate(ctx context.Context, img image.Image) (map3d.Fix, error) {
	return w.client.Locate(ctx, img)
}
func (w winFollowIO) LocateAt(ctx context.Context, img image.Image, t float64) (map3d.Fix, error) {
	return w.client.LocateAt(ctx, img, t)
}
func (w winFollowIO) Move(ctx context.Context, dx, dy int) error {
	return w.d.MouseMoveRel(ctx, dx, dy)
}
func (w winFollowIO) Key(ctx context.Context, key string, down bool) error {
	if down {
		return w.d.KeyDown(ctx, key)
	}
	return w.d.KeyUp(ctx, key)
}
func (w winFollowIO) Foreground() bool { return w.d.Foreground() }

// window runs the follower against the game window (follow.Run). It starts
// once the game is in front and stops at once on the stop key. It logs the
// fixes and the ticks (one row per 50 ms) to the timeline, saves the frames
// the map could not place (one a second) and one every two seconds, and
// prints a line a second.
func (r *followRun) window(ctx context.Context, title string, limit time.Duration) error {
	src, err := newWindowSource(ctx, title, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	d := src.d
	fmt.Fprintf(r.stdout, "click the game window: the run starts once it is in front; %s stops it\n", r.stopKey)
	for wait := time.Now(); !d.Foreground(); {
		if win32.KeyPressed(r.stopKey) || time.Since(wait) > 2*time.Minute {
			return errors.New("follow: the game window never came to the front")
		}
		if err := sleepCtx(ctx, 200*time.Millisecond); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	start := time.Now()
	var lastLost, lastKeep, lastPrint, lastRow time.Time
	sumX, sumY := 0, 0
	saving := make(chan struct{}, 1)
	opts := follow.RunOptions{
		Forward: r.forward, Sprint: r.sprint,
		// A local capture runs beside the input; only the elevated
		// helper's one pipe needs them taken in turn.
		Serial:      d.Elevated(),
		FixInterval: r.fixInterval,
		Stop:        func() bool { return win32.KeyPressed(r.stopKey) },
		OnFix: func(img image.Image, fix map3d.Fix, captured time.Time) {
			r.logFix(fix, captured, start)
			keep := !fix.Located() && captured.Sub(lastLost) >= time.Second
			if keep {
				lastLost = captured
			}
			if r.keepFrames || captured.Sub(lastKeep) >= 2*time.Second {
				keep, lastKeep = true, captured
			}
			if !keep {
				return
			}
			save := func(t float64, state string) {
				saveJPEG(filepath.Join(r.out, "frames", fmt.Sprintf("%07.2f-%s.jpg", t, state)), img)
			}
			if r.keepFrames { // every frame, in order: the next fix waits for the file
				save(captured.Sub(start).Seconds(), fix.State)
				return
			}
			select {
			case saving <- struct{}{}:
				go func(t float64, state string) {
					defer func() { <-saving }()
					save(t, state)
				}(captured.Sub(start).Seconds(), fix.State)
			default:
			}
		},
		OnTick: func(now time.Time, dec follow.Decision) {
			st := dec.Status
			sumX, sumY = sumX+dec.DX, sumY+dec.DY
			if now.Sub(lastRow) >= 50*time.Millisecond || dec.Done {
				r.tl.write(followRow{Kind: "tick", At: now, T: now.Sub(start).Seconds(), Status: &st, DX: sumX, DY: sumY, Forward: dec.Forward})
				lastRow, sumX, sumY = now, 0, 0
			}
			if now.Sub(lastPrint) >= time.Second {
				lastPrint = now
				fmt.Fprintf(r.stdout, "%6.1fs route %s ±%.1f %-6s yaw err %+6.1f° pitch err %+6.1f° off %4.1f fix %.1fs ago pace x%.2f arm %.1f%s%s%s\n",
					now.Sub(start).Seconds(), clock(st.S), st.Sigma, st.Mode, follow.Wrap(st.YawDes-st.YawEst), st.PitchDes-st.PitchEst,
					st.Offset, st.FixAgeS, st.Pace, st.Arm, map[bool]string{true: " moving", false: ""}[dec.Forward],
					map[bool]string{true: " sprint", false: ""}[dec.Sprint], map[bool]string{true: " blind", false: ""}[st.Blind])
			}
		},
		OnPause: func(now time.Time, why string) {
			r.tl.write(followRow{Kind: "pause", At: now, T: now.Sub(start).Seconds(), Note: why})
		},
	}
	res, err := follow.Run(ctx, r.f, winFollowIO{d: d, client: r.client}, opts)
	switch {
	case res.Stopped:
		fmt.Fprintf(r.stdout, "stopped by %s\n", r.stopKey)
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintln(r.stdout, "time limit reached")
		return nil
	case res.Arrived:
		fmt.Fprintf(r.stdout, "arrived at route %s in %.1f s\n", clock(res.Last.S), time.Since(start).Seconds())
	}
	return err
}

func (r *followRun) logFix(fix map3d.Fix, at, start time.Time) {
	row := followRow{Kind: "fix", At: at, T: at.Sub(start).Seconds(), State: fix.State, Inliers: fix.Inliers, RouteT: fix.RouteT, MS: fix.MS["total"]}
	if len(fix.Forward) == 3 {
		row.Yaw, row.Pitch = follow.ViewAngles([3]float64{fix.Forward[0], fix.Forward[1], fix.Forward[2]})
		row.Pos, row.View = fix.Position, fix.Forward
	}
	r.tl.write(row)
	_ = r.live.Write(map3d.LiveRow{At: at, T: row.T, Source: "follow", Fix: fix})
}

// followReplay runs the follower over recorded frames, sending nothing, and
// compares the view it asks for with the view each frame shows: a person's
// recorded run is a run that worked.
func followReplay(ctx context.Context, f *follow.Follower, client *map3d.Client, dir string, fps float64, tl *timeline, stdout io.Writer) error {
	src, err := newFrameDir(dir, fps)
	if err != nil {
		return err
	}
	start := time.Unix(0, 0)
	type cmp struct{ s, yaw, pitch float64 }
	var diffs []cmp
	started := false
	for ctx.Err() == nil {
		img, t, _, err := src.Next(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		at := start.Add(time.Duration(t * float64(time.Second)))
		fix, err := client.Locate(ctx, img)
		if err != nil {
			return err
		}
		if err := f.OnFix(fix, at); err != nil {
			if !started && errors.Is(err, follow.ErrOffRoute) {
				continue // the recording starts outside the stretch
			}
			return err
		}
		dec := f.Tick(at)
		st := dec.Status
		tl.write(followRow{Kind: "replay", At: at, T: t, State: fix.State, Inliers: fix.Inliers, Status: &st, DX: dec.DX, DY: dec.DY, Forward: dec.Forward})
		if fix.Located() {
			started = true
			yaw, pitch := follow.ViewAngles([3]float64{fix.Forward[0], fix.Forward[1], fix.Forward[2]})
			diffs = append(diffs, cmp{st.S, follow.Wrap(st.YawDes - yaw), st.PitchDes - pitch})
		}
		if dec.Done {
			break
		}
	}
	fmt.Fprintln(stdout, "\nthe view the follower asks for against the recorded one, by 5 s of route:")
	fmt.Fprintln(stdout, "route        frames  |yaw diff| p50  p80   pitch diff p50")
	sort.Slice(diffs, func(i, j int) bool { return diffs[i].s < diffs[j].s })
	for i := 0; i < len(diffs); {
		bin := math.Floor(diffs[i].s/5) * 5
		var ys, ps []float64
		for ; i < len(diffs) && math.Floor(diffs[i].s/5)*5 == bin; i++ {
			ys, ps = append(ys, math.Abs(diffs[i].yaw)), append(ps, diffs[i].pitch)
		}
		fmt.Fprintf(stdout, "%s-%s %6d  %13.1f %5.1f   %+14.1f\n", clock(bin), clock(bin+5), len(ys), pct(ys, 50), pct(ys, 80), pct(ps, 50))
	}
	return nil
}

type timeline struct {
	mu  sync.Mutex
	f   *os.File
	enc *json.Encoder
}

func newTimeline(dir string) (*timeline, error) {
	f, err := os.Create(filepath.Join(dir, "timeline.jsonl"))
	if err != nil {
		return nil, err
	}
	return &timeline{f: f, enc: json.NewEncoder(f)}, nil
}

func (t *timeline) write(r followRow) {
	t.mu.Lock()
	defer t.mu.Unlock()
	_ = t.enc.Encode(r)
}

func (t *timeline) close() { _ = t.f.Close() }

func saveJPEG(path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	defer f.Close()
	_ = jpeg.Encode(f, img, &jpeg.Options{Quality: 80})
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// fromProfile sets a flag's value from a calibration profile when the
// command line did not give it and the profile knows it.
func fromProfile(given map[string]bool, v *float64, p float64, name string) {
	if !given[name] && p > 0 {
		*v = p
	}
}
