package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/nav"
)

const calibrateUsage = "usage: aliceloop calibrate MAP --window TITLE --plan FILE [--hud FILE] [--hfov DEG] [--server URL] [--out FILE] [--save GAME]"

// calibrationPlan is a game's control test: inputs whose effect the 3D map
// localizer measures (docs/video-route.md §13.2, §13.4 stage 2). It is game
// data, like key bindings: the engine only sends the steps and measures.
type calibrationPlan struct {
	Note string `json:"note,omitempty"`
	// SettleMS waits after a test's steps before measuring (default 600).
	SettleMS int               `json:"settle_ms,omitempty"`
	Tests    []calibrationTest `json:"tests"`
}

type calibrationTest struct {
	Name   string     `json:"name"`
	Note   string     `json:"note,omitempty"`
	Steps  []nav.Step `json:"steps"`
	Repeat int        `json:"repeat,omitempty"`
}

// calibrationPose is the median of a few located fixes.
type calibrationPose struct {
	Position []float64 `json:"position"`
	Yaw      float64   `json:"yaw_deg"`
	Pitch    float64   `json:"pitch_deg"`
	Inliers  int       `json:"inliers"`
}

type calibrationResult struct {
	Name   string           `json:"name"`
	Run    int              `json:"run"`
	OK     bool             `json:"ok"`
	Miss   string           `json:"miss,omitempty"`
	Before *calibrationPose `json:"before,omitempty"`
	After  *calibrationPose `json:"after,omitempty"`
	// Horizontal and Vertical are the camera's displacement in map units;
	// Along is the horizontal part along the camera's heading before the
	// test (negative: backward); Yaw and Pitch the view's turn in degrees.
	Horizontal float64 `json:"horizontal"`
	Vertical   float64 `json:"vertical"`
	Along      float64 `json:"along"`
	Yaw        float64 `json:"yaw_deg"`
	Pitch      float64 `json:"pitch_deg"`
	// MouseDX and MouseDY sum the test's relative mouse moves, for the
	// pixels a degree of yaw and pitch take.
	MouseDX int     `json:"mouse_dx,omitempty"`
	MouseDY int     `json:"mouse_dy,omitempty"`
	StepsMS float64 `json:"steps_ms"`
}

// calibrate sends each test's inputs to the game window and measures with
// the model service what they did. Every key a test presses is released
// after it, and again when calibrate ends for any reason; every mouse turn is
// turned back after it, so each test starts from the same view.
func calibrate(ctx context.Context, args []string, c config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("calibrate", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	planPath := fs.String("plan", "", "JSON control test plan")
	hud := fs.String("hud", "", "JSON file of HUD boxes (as for locate)")
	hfov := fs.Float64("hfov", 0, "the live camera's horizontal field of view in degrees")
	server := fs.String("server", "", "a running model service's URL instead of starting one")
	out := fs.String("out", "", "result file (default MAP/live/calibrate-TIME.json)")
	save := fs.String("save", "", "game id (a recipe's game.id) whose calibration profile the measured gains, --hfov and the camera's arm go to")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *window == "" || *planPath == "" {
		return errors.New(calibrateUsage)
	}
	plan, err := readCalibrationPlan(*planPath)
	if err != nil {
		return err
	}
	dir := mapDir(pos[0])
	if _, err := os.Stat(filepath.Join(dir, "map.json")); err != nil {
		return fmt.Errorf("calibrate: %s is not a route map: %w", dir, err)
	}
	cfg := map3d.Config{HFOVDeg: *hfov}
	if *hud != "" {
		if cfg.HUD, err = readHUD(*hud); err != nil {
			return err
		}
	}
	if *out == "" {
		*out = filepath.Join(dir, "live", "calibrate-"+time.Now().Format("20060102-150405")+".json")
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	client, stop, err := locateService(ctx, c, dir, *server, filepath.Join(filepath.Dir(*out), "service.log"), stdout)
	if err != nil {
		return err
	}
	defer stop()
	if err := client.Configure(ctx, cfg); err != nil {
		return err
	}
	src, err := newWindowSource(ctx, *window, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	pressed := map[string]bool{}
	releaseAll := func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		for k := range pressed {
			_ = src.d.KeyUp(rctx, k)
			delete(pressed, k)
		}
	}
	defer releaseAll()

	// Input goes to the window in front: wait for the game there, before
	// the first test and again whenever it leaves.
	front := func() error {
		if src.d.Foreground() {
			return nil
		}
		fmt.Fprintln(stdout, "click the game window: calibration goes on once it is in front")
		for wait := time.Now(); !src.d.Foreground(); {
			if time.Since(wait) > 2*time.Minute {
				return errors.New("calibrate: the game window never came to the front")
			}
			if err := sleepCtx(ctx, 200*time.Millisecond); err != nil {
				return err
			}
		}
		return sleepCtx(ctx, time.Second)
	}

	var results []calibrationResult
	for _, t := range plan.Tests {
		for run := 1; run <= max(1, t.Repeat); run++ {
			if ctx.Err() != nil {
				break
			}
			if err := front(); err != nil {
				return err
			}
			r := calibrationResult{Name: t.Name, Run: run}
			before, miss := measurePose(ctx, client, src)
			if before == nil {
				r.Miss = "before: " + miss
				results = append(results, r)
				fmt.Fprintf(stdout, "%-24s run %d: not located before (%s)\n", t.Name, run, miss)
				continue
			}
			start := time.Now()
			err := nav.Execute(ctx, src.d, nav.Choice{ID: t.Name, Steps: t.Steps})
			r.StepsMS = float64(time.Since(start).Microseconds()) / 1e3
			for _, s := range t.Steps {
				switch s.Action {
				case "key_down":
					pressed[s.Key] = true
				case "key_up":
					delete(pressed, s.Key)
				case "mouse_move_rel":
					r.MouseDX += s.DX
					r.MouseDY += s.DY
				}
			}
			releaseAll()
			if err != nil {
				return fmt.Errorf("calibrate %s: %w", t.Name, err)
			}
			if err := bridge.Wait(ctx, time.Duration(plan.SettleMS)*time.Millisecond); err != nil {
				break
			}
			after, miss := measurePose(ctx, client, src)
			r.Before, r.After = before, after
			if after == nil {
				r.Miss = "after: " + miss
			} else {
				r.OK = true
				compare(&r)
			}
			results = append(results, r)
			fmt.Fprintln(stdout, calibrationLine(r))
			// Turn the view back, measured or not: a turn that left the
			// map's views behind would otherwise fail every later test.
			if r.MouseDX != 0 || r.MouseDY != 0 {
				back := nav.Step{Action: "mouse_move_rel", DX: -r.MouseDX, DY: -r.MouseDY}
				if err := nav.Execute(ctx, src.d, nav.Choice{ID: t.Name + "_back", Steps: []nav.Step{back}}); err != nil {
					return fmt.Errorf("calibrate %s: turning back: %w", t.Name, err)
				}
				if err := bridge.Wait(ctx, time.Duration(plan.SettleMS)*time.Millisecond); err != nil {
					break
				}
			}
		}
	}
	raw, _ := json.MarshalIndent(map[string]any{"plan": *planPath, "map": dir, "at": time.Now(), "results": results}, "", " ")
	if err := os.WriteFile(*out, raw, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nwrote %s\n", *out)
	fmt.Fprint(stdout, calibrationSummary(results))
	if *save != "" {
		path, what, err := saveCalibration("", *save, pos[0], *hfov, results, *out)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "\ncalibration profile %s: %s\n", path, what)
	}
	return nil
}

// calibrated is what a calibration's results measure: the mouse's pixels
// per degree of yaw (tests that only moved the mouse sideways) and of
// pitch (only up or down), and the camera's arm (only sideways), each the
// median over its tests; 0 where no test measured it.
func calibrated(rs []calibrationResult) (yawPx, pitchPx, arm float64) {
	var ys, ps, as []float64
	for _, r := range rs {
		if !r.OK {
			continue
		}
		if r.MouseDX != 0 && r.MouseDY == 0 && math.Abs(r.Yaw) > 2 {
			ys = append(ys, math.Abs(float64(r.MouseDX)/r.Yaw))
		}
		if r.MouseDY != 0 && r.MouseDX == 0 && math.Abs(r.Pitch) > 2 {
			ps = append(ps, math.Abs(float64(r.MouseDY)/r.Pitch))
		}
		if a, ok := cameraArm(r); ok {
			as = append(as, a)
		}
	}
	med := func(v []float64) float64 {
		if len(v) == 0 {
			return 0
		}
		sort.Float64s(v)
		if n := len(v); n%2 == 0 {
			return (v[n/2-1] + v[n/2]) / 2
		}
		return v[len(v)/2]
	}
	return med(ys), med(ps), med(as)
}

// saveCalibration writes what the results measured (and hfov when given)
// into game's calibration profile under dir (pkg/calib), keeping the
// values the results did not measure.
func saveCalibration(dir, game, mapName string, hfov float64, rs []calibrationResult, from string) (string, string, error) {
	p, _, err := calib.Load(dir, game)
	if err != nil {
		return "", "", err
	}
	yaw, pitch, arm := calibrated(rs)
	if yaw == 0 && pitch == 0 && arm == 0 && hfov == 0 {
		return "", "", errors.New("calibrate: nothing was measured to save: the plan needs mouse tests that only turn the view, located before and after")
	}
	how := "aliceloop calibrate " + time.Now().Format("2006-01-02") + " (" + from + ")"
	var what []string
	if yaw > 0 {
		p.YawPxPerDegree = yaw
		p.Note("yaw_px_per_degree", how)
		what = append(what, fmt.Sprintf("yaw %.2f px/°", yaw))
	}
	if pitch > 0 {
		p.PitchPxPerDegree = pitch
		p.Note("pitch_px_per_degree", how)
		what = append(what, fmt.Sprintf("pitch %.2f px/°", pitch))
	}
	if hfov > 0 {
		p.HFOVDeg = hfov
		p.Note("hfov_deg", "given to "+how)
		what = append(what, fmt.Sprintf("hfov %.1f°", hfov))
	}
	if arm > 0 {
		name := filepath.Base(mapName)
		if p.CameraArm == nil {
			p.CameraArm = map[string]float64{}
		}
		p.CameraArm[name] = arm
		p.Note("camera_arm."+name, how)
		what = append(what, fmt.Sprintf("camera arm %.2f in %s", arm, name))
	}
	path, err := calib.Save(dir, p)
	return path, strings.Join(what, ", "), err
}

func readCalibrationPlan(path string) (calibrationPlan, error) {
	var p calibrationPlan
	b, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, fmt.Errorf("%s: %w", path, err)
	}
	if len(p.Tests) == 0 {
		return p, fmt.Errorf("%s has no tests", path)
	}
	if p.SettleMS <= 0 {
		p.SettleMS = 600
	}
	for _, t := range p.Tests {
		if t.Name == "" || len(t.Steps) == 0 || t.Repeat < 0 || t.Repeat > 10 {
			return p, fmt.Errorf("%s: test %q needs a name, steps and repeat 0–10", path, t.Name)
		}
		for _, s := range t.Steps {
			switch s.Action {
			case "key_down", "key_up", "key_hold", "key_tap", "mouse_move_rel", "wait":
			default:
				return p, fmt.Errorf("%s: test %s: unknown step %q", path, t.Name, s.Action)
			}
			if s.DurationMS < 0 || s.DurationMS > 10000 {
				return p, fmt.Errorf("%s: test %s: duration_ms must be 0–10000", path, t.Name)
			}
		}
	}
	return p, nil
}

// measurePose takes the median of three located fixes, trying up to eight
// frames.
func measurePose(ctx context.Context, client *map3d.Client, src *windowSource) (*calibrationPose, string) {
	var fixes []map3d.Fix
	miss := "no frame"
	for i := 0; i < 8 && len(fixes) < 3 && ctx.Err() == nil; i++ {
		img, _, _, err := src.Next(ctx)
		if err != nil {
			return nil, err.Error()
		}
		f, err := client.Locate(ctx, img)
		if err != nil {
			return nil, err.Error()
		}
		if f.Located() {
			fixes = append(fixes, f)
		} else {
			miss = fmt.Sprintf("%s (%d inliers)", f.State, f.Inliers)
		}
	}
	if len(fixes) < 2 {
		return nil, miss
	}
	med := func(get func(map3d.Fix) float64) float64 {
		v := make([]float64, len(fixes))
		for i, f := range fixes {
			v[i] = get(f)
		}
		sort.Float64s(v)
		return v[len(v)/2]
	}
	p := &calibrationPose{Position: make([]float64, 3)}
	for k := range p.Position {
		p.Position[k] = med(func(f map3d.Fix) float64 { return f.Position[k] })
	}
	p.Yaw = med(func(f map3d.Fix) float64 { return f.YawDeg })
	p.Pitch = med(func(f map3d.Fix) float64 { return f.PitchDeg })
	p.Inliers = int(med(func(f map3d.Fix) float64 { return float64(f.Inliers) }))
	return p, ""
}

// compare fills in the displacement and turn between before and after, in
// the map's frame: +Y up, yaw degrees to the right of -Z.
func compare(r *calibrationResult) {
	b, a := r.Before, r.After
	dx, dy, dz := a.Position[0]-b.Position[0], a.Position[1]-b.Position[1], a.Position[2]-b.Position[2]
	r.Horizontal, r.Vertical = math.Hypot(dx, dz), dy
	yaw := b.Yaw * math.Pi / 180
	r.Along = dx*math.Sin(yaw) - dz*math.Cos(yaw)
	r.Yaw = nav.NormalizeDegrees(a.Yaw - b.Yaw)
	r.Pitch = a.Pitch - b.Pitch
}

// cameraArm is how far behind the actor the camera hangs, from a test
// that only turned the view: the camera swings about the actor, so its
// path is the chord of the turn's arc. A follow leg takes the player's arm
// for the author's times its arm_ratio (docs/follow.md).
func cameraArm(r calibrationResult) (float64, bool) {
	if !r.OK || r.MouseDX == 0 || r.MouseDY != 0 || math.Abs(r.Yaw) < 5 || math.Abs(r.Yaw) > 120 {
		return 0, false
	}
	return r.Horizontal / (2 * math.Sin(math.Abs(r.Yaw)*math.Pi/360)), true
}

func calibrationLine(r calibrationResult) string {
	if !r.OK {
		return fmt.Sprintf("%-24s run %d: %s", r.Name, r.Run, r.Miss)
	}
	s := fmt.Sprintf("%-24s run %d: horizontal %5.2f (along %+5.2f) vertical %+5.2f  yaw %+6.1f° pitch %+6.1f°  %4.0f ms",
		r.Name, r.Run, r.Horizontal, r.Along, r.Vertical, r.Yaw, r.Pitch, r.StepsMS)
	if r.MouseDX != 0 && math.Abs(r.Yaw) > 1 {
		s += fmt.Sprintf("  %.1f px/° yaw", math.Abs(float64(r.MouseDX)/r.Yaw))
	}
	if arm, ok := cameraArm(r); ok {
		s += fmt.Sprintf("  camera arm %.1f", arm)
	}
	if r.MouseDY != 0 && math.Abs(r.Pitch) > 1 {
		s += fmt.Sprintf("  %.1f px/° pitch", math.Abs(float64(r.MouseDY)/r.Pitch))
	}
	return s
}

// calibrationSummary averages each test's runs.
func calibrationSummary(rs []calibrationResult) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "\nTEST\tRUNS\tHORIZONTAL\tALONG\tVERTICAL\tYAW°\tPITCH°")
	order := []string{}
	by := map[string][]calibrationResult{}
	for _, r := range rs {
		if _, ok := by[r.Name]; !ok {
			order = append(order, r.Name)
		}
		by[r.Name] = append(by[r.Name], r)
	}
	for _, name := range order {
		var ok []calibrationResult
		for _, r := range by[name] {
			if r.OK {
				ok = append(ok, r)
			}
		}
		if len(ok) == 0 {
			fmt.Fprintf(w, "%s\t0\t-\t-\t-\t-\t-\n", name)
			continue
		}
		var h, a, v, y, p float64
		for _, r := range ok {
			h, a, v, y, p = h+r.Horizontal, a+r.Along, v+r.Vertical, y+r.Yaw, p+r.Pitch
		}
		n := float64(len(ok))
		fmt.Fprintf(w, "%s\t%d\t%.2f\t%+.2f\t%+.2f\t%+.1f\t%+.1f\n", name, len(ok), h/n, a/n, v/n, y/n, p/n)
	}
	w.Flush()
	return b.String()
}
