package main

import (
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

	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/calib"
	"github.com/portwatcher/aliceloop/pkg/combat"
	"github.com/portwatcher/aliceloop/pkg/config"
)

const combatUsage = "usage: aliceloop combat --window TITLE --spec FILE [--seconds N] [--fight --yaw-px N [--hfov DEG]] [--game ID] [--stop-key F8]"

// combatCommand shows what a fight reads from the game window, without
// input: whether an enemy is selected, where its overhead bar is, the
// health left and each skill slot's brightness, twice a second, so a
// spec's boxes and thresholds can be set on the live game. With --fight it
// fights one fight (pkg/combat) without a recipe: nothing reads the
// target's distance then, so it never walks in.
func combatCommand(ctx context.Context, args []string, _ config.Config, stdout io.Writer) error {
	fs := flag.NewFlagSet("combat", flag.ContinueOnError)
	window := fs.String("window", "", "game window title")
	specPath := fs.String("spec", "", "JSON fight spec (pkg/combat.Spec)")
	seconds := fs.Float64("seconds", 60, "stop after this long")
	fight := fs.Bool("fight", false, "fight one fight instead of only reading")
	yawPx := fs.Float64("yaw-px", 0, "mouse pixels per degree of yaw (calibrate)")
	hfov := fs.Float64("hfov", 0, "the camera's horizontal field of view")
	game := fs.String("game", "", "game id whose calibration profile gives --yaw-px and --hfov when not given (aliceloop calibrate --save)")
	stopKey := fs.String("stop-key", "F8", "key that stops at once")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 || *window == "" || *specPath == "" {
		return errors.New(combatUsage)
	}
	if *game != "" {
		prof, ok, err := calib.Load("", *game)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("combat: no calibration profile for %s: aliceloop calibrate MAP ... --save %s", *game, *game)
		}
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		fromProfile(given, yawPx, prof.YawPxPerDegree, "yaw-px")
		fromProfile(given, hfov, prof.HFOVDeg, "hfov")
	}
	raw, err := os.ReadFile(*specPath)
	if err != nil {
		return err
	}
	var spec combat.Spec
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&spec); err != nil {
		return fmt.Errorf("%s: %w", *specPath, err)
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	out := filepath.Join(config.HomeDir(), "runs", "combat", time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(filepath.Join(out, "frames"), 0o755); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(out, "frames.jsonl"))
	if err != nil {
		return err
	}
	defer log.Close()
	src, err := newWindowSource(ctx, *window, 0)
	if err != nil {
		return err
	}
	defer src.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(*seconds*float64(time.Second)))
	defer cancel()
	fmt.Fprintf(stdout, "reading %s; frames and readings in %s; %s stops\n", *window, out, *stopKey)
	start := time.Now()
	var lastPrint, lastSave time.Time
	show := func(img image.Image, f combat.Features, at time.Time) {
		row := map[string]any{"t": at.Sub(start).Seconds(), "features": f, "marker_x": f.MarkerX, "marker_y": f.MarkerY}
		b, _ := json.Marshal(row)
		fmt.Fprintln(log, string(b))
		if at.Sub(lastSave) >= 2*time.Second {
			lastSave = at
			saveJPEG(filepath.Join(out, "frames", fmt.Sprintf("%07.2f.jpg", at.Sub(start).Seconds())), img)
		}
		if at.Sub(lastPrint) < 500*time.Millisecond {
			return
		}
		lastPrint = at
		var skills []string
		for i, k := range spec.Skills {
			if k.Slot != nil {
				skills = append(skills, fmt.Sprintf("%s %.0f%s", k.Name, f.Bright[i], map[bool]string{true: "✓", false: "·"}[f.Ready[i]]))
			}
		}
		marker := "none"
		if f.Marker {
			marker = fmt.Sprintf("%+.0f px", f.MarkerX-float64(f.Width)/2)
		}
		fmt.Fprintf(stdout, "%6.1fs target %-5v (%4d px) marker %-8s hp %3.0f%%  %s\n", at.Sub(start).Seconds(), f.Target,
			f.NamePixels, marker, f.HP*100, strings.Join(skills, "  "))
	}
	if !*fight {
		for ctx.Err() == nil && !win32.KeyPressed(*stopKey) {
			img, err := src.d.CaptureRaw(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			show(img, spec.Measure(img), time.Now())
		}
		return nil
	}
	f, err := combat.New(spec, combat.Params{YawPxPerDeg: *yawPx, HFOVDeg: *hfov})
	if err != nil {
		return err
	}
	res, err := combat.Run(ctx, f, combatWin{src.d}, combat.RunOptions{
		Serial:  src.d.Elevated(),
		Stop:    func() bool { return win32.KeyPressed(*stopKey) },
		OnFrame: func(img image.Image, ft combat.Features, _ combat.Checks, at time.Time) { show(img, ft, at) },
	})
	b, _ := json.Marshal(res)
	fmt.Fprintf(stdout, "fight: %s\n", b)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// combatWin is the game window's driver as pkg/combat's IO.
type combatWin struct{ d *win32.Driver }

func (w combatWin) Capture(ctx context.Context) (image.Image, error) { return w.d.CaptureRaw(ctx) }
func (w combatWin) Move(ctx context.Context, dx, dy int) error       { return w.d.MouseMoveRel(ctx, dx, dy) }
func (w combatWin) Key(ctx context.Context, key string, down bool) error {
	if down {
		return w.d.KeyDown(ctx, key)
	}
	return w.d.KeyUp(ctx, key)
}
func (w combatWin) Foreground() bool { return w.d.Foreground() }
