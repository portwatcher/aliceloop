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
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"
)

const followUsage = "usage: aliceloop follow MAP (--window TITLE | --frames DIR) --from S [--to S] [--swim FROM:TO]... " +
	"--yaw-px N --pitch-px N [--invert-pitch] [--hold] [--sprint KEY [--sprint-s S] [--sprint-rest-s S]] [--hud FILE] [--hfov DEG] [--seconds N] [--stop-key F8]"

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
// sending no input.
func followCommand(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("follow", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	frames := fs.String("frames", "", "directory of recorded frames to replay without input")
	framesFPS := fs.Float64("frames-fps", 10, "the frames' rate")
	from := fs.Float64("from", 0, "route time to start from (source-video seconds)")
	to := fs.Float64("to", 0, "route time to stop at (0: the end)")
	var swim spans
	fs.Var(&swim, "swim", "FROM:TO stretch of the route swum (repeatable); the rest is walked")
	yawPx := fs.Float64("yaw-px", 0, "mouse pixels per degree of yaw (calibrate)")
	pitchPx := fs.Float64("pitch-px", 0, "mouse pixels per degree of pitch (calibrate)")
	invert := fs.Bool("invert-pitch", false, "the game inverts the mouse's pitch")
	hold := fs.Bool("hold", false, "align the view in place, without moving")
	adapt := fs.Bool("adapt", true, "refine the gains from the turns each fix measures")
	lookahead := fs.Float64("lookahead", 0, "map units of path ahead to take the view from (default 1.5)")
	pitchOffset := fs.Float64("pitch-offset", 0, "degrees added to the author's pitch")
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
	if len(pos) != 1 || (*window == "") == (*frames == "") {
		return errors.New(followUsage)
	}
	if *frames != "" && *yawPx == 0 {
		*yawPx, *pitchPx = 4, 4 // a replay sends nothing; any gain will do
	}
	dir := mapDir(pos[0])
	route, err := map3d.LoadRoute(dir)
	if err != nil {
		return err
	}
	track, err := follow.NewTrack(route, swim, 0.25)
	if err != nil {
		return err
	}
	f, err := follow.New(track, follow.Gains{YawPxPerDeg: *yawPx, PitchPxPerDeg: *pitchPx, InvertPitch: *invert},
		follow.Params{From: *from, To: *to, Lookahead: *lookahead, PitchOffsetDeg: *pitchOffset, Hold: *hold, AdaptGains: *adapt,
			SprintS: map[bool]float64{true: *sprintS}[*sprintKey != ""], SprintRestS: *sprintRest})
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
	fmt.Fprintf(stdout, "following %s from %.1f to %.1f; timeline %s\n", dir, *from, track.End(), out)
	if *frames != "" {
		return followReplay(ctx, f, client, *frames, *framesFPS, tl, stdout)
	}
	run := followRun{f: f, client: client, tl: tl, live: live, stopKey: *stopKey, forward: *forwardKey, sprint: *sprintKey, out: out, stdout: stdout}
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

	fmu sync.Mutex // the follower
	dmu sync.Mutex // the driver
}

// window runs the follower against the game window: one loop captures and
// localizes, the other ticks the follower every 10 ms and sends its mouse
// moves (small and often, so the camera turns smoothly) and the forward and
// sprint keys. Input waits until the game is in front, pauses when it is
// not, and stops at once on the stop key; the keys are released whatever
// ends the run.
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
	errc := make(chan error, 1)
	go r.perceive(ctx, src, start, errc)

	held := map[string]bool{}
	up := func(key string) {
		if !held[key] {
			return
		}
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		r.dmu.Lock()
		_ = d.KeyUp(rctx, key)
		r.dmu.Unlock()
		held[key] = false
	}
	down := func(key string) error {
		if held[key] || key == "" {
			return nil
		}
		r.dmu.Lock()
		defer r.dmu.Unlock()
		held[key] = true
		return d.KeyDown(ctx, key)
	}
	release := func() {
		up(r.sprint)
		up(r.forward)
	}
	defer release()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	lastPrint, lastRow := time.Time{}, time.Time{}
	sumX, sumY := 0, 0
	for {
		var now time.Time
		select {
		case <-ctx.Done():
			fmt.Fprintln(r.stdout, "time limit reached")
			return nil
		case err := <-errc:
			return err
		case now = <-tick.C:
		}
		if win32.KeyPressed(r.stopKey) {
			release()
			fmt.Fprintf(r.stdout, "stopped by %s\n", r.stopKey)
			return nil
		}
		if !d.Foreground() {
			release()
			r.tl.write(followRow{Kind: "pause", At: now, T: now.Sub(start).Seconds(), Note: "the game is not in front"})
			continue
		}
		r.fmu.Lock()
		dec := r.f.Tick(now)
		r.fmu.Unlock()
		if dec.DX != 0 || dec.DY != 0 {
			r.dmu.Lock()
			err = d.MouseMoveRel(ctx, dec.DX, dec.DY)
			r.dmu.Unlock()
		}
		if err == nil && dec.Forward {
			err = down(r.forward)
		}
		if err == nil && dec.Forward && dec.Sprint {
			err = down(r.sprint)
		}
		if !dec.Forward || !dec.Sprint {
			up(r.sprint)
		}
		if !dec.Forward {
			up(r.forward)
		}
		st := dec.Status
		sumX, sumY = sumX+dec.DX, sumY+dec.DY
		if now.Sub(lastRow) >= 50*time.Millisecond || dec.Done || err != nil {
			r.tl.write(followRow{Kind: "tick", At: now, T: now.Sub(start).Seconds(), Status: &st, DX: sumX, DY: sumY, Forward: dec.Forward})
			lastRow, sumX, sumY = now, 0, 0
		}
		if err != nil {
			return fmt.Errorf("follow: input: %w", err)
		}
		if now.Sub(lastPrint) >= time.Second {
			lastPrint = now
			fmt.Fprintf(r.stdout, "%6.1fs route %s %-6s yaw err %+6.1f° pitch err %+6.1f° off %4.1f fix %.1fs ago%s\n",
				now.Sub(start).Seconds(), clock(st.S), st.Mode, follow.Wrap(st.YawDes-st.YawEst), st.PitchDes-st.PitchEst,
				st.Offset, st.FixAgeS, map[bool]string{true: " moving", false: ""}[dec.Forward]+map[bool]string{true: " sprint", false: ""}[dec.Sprint])
		}
		if dec.Done {
			release()
			if dec.Err != nil {
				return dec.Err
			}
			fmt.Fprintf(r.stdout, "arrived at route %s in %.1f s\n", clock(st.S), now.Sub(start).Seconds())
			return nil
		}
	}
}

// perceive captures and localizes as fast as the service answers, feeding
// the follower; it saves the frames the map could not place (one a second)
// and one every two seconds.
func (r *followRun) perceive(ctx context.Context, src *windowSource, start time.Time, errc chan<- error) {
	var lastLost, lastKeep time.Time
	saving := make(chan struct{}, 1)
	// A local capture runs beside the input; only the elevated helper's
	// one pipe needs them taken in turn.
	shared := src.d.Elevated()
	for ctx.Err() == nil {
		if shared {
			r.dmu.Lock()
		}
		img, err := src.d.CaptureRaw(ctx)
		if shared {
			r.dmu.Unlock()
		}
		captured := time.Now()
		if err == nil {
			var fix map3d.Fix
			if fix, err = r.client.Locate(ctx, img); err == nil {
				r.fmu.Lock()
				err = r.f.OnFix(fix, captured)
				r.fmu.Unlock()
				r.logFix(fix, captured, start)
				keep := !fix.Located() && captured.Sub(lastLost) >= time.Second
				if keep {
					lastLost = captured
				}
				if captured.Sub(lastKeep) >= 2*time.Second {
					keep, lastKeep = true, captured
				}
				if keep {
					select {
					case saving <- struct{}{}:
						go func(img image.Image, t float64, state string) {
							defer func() { <-saving }()
							saveJPEG(filepath.Join(r.out, "frames", fmt.Sprintf("%07.2f-%s.jpg", t, state)), img)
						}(img, captured.Sub(start).Seconds(), fix.State)
					default:
					}
				}
			}
		}
		if err != nil {
			if ctx.Err() == nil {
				select {
				case errc <- err:
				default:
				}
			}
			return
		}
	}
}

func (r *followRun) logFix(fix map3d.Fix, at, start time.Time) {
	row := followRow{Kind: "fix", At: at, T: at.Sub(start).Seconds(), State: fix.State, Inliers: fix.Inliers, RouteT: fix.RouteT, MS: fix.MS["total"]}
	if len(fix.Forward) == 3 {
		row.Yaw, row.Pitch = follow.ViewAngles([3]float64{fix.Forward[0], fix.Forward[1], fix.Forward[2]})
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
