package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/loop"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// record captures a person doing a task once: their input through Windows
// Raw Input and, in parallel, frames of the target window with the readings a
// recipe's ROIs give on them. The result is a tape for `compile --tape`; it
// is reference material, never something the engine replays blind.
func record(ctx context.Context, args []string, c config.Config) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	out := fs.String("o", "", "output tape JSON; frames go to the adjacent .frames directory")
	window := fs.String("window", "", "target window title to capture (Windows)")
	recipePath := fs.String("recipe", "", "recipe whose target and ROIs produce frame readings")
	name := fs.String("name", "", "tape name (default: output file name)")
	anchor := fs.String("anchor", "", "reset point description, such as the teleport waypoint")
	stopKey := fs.String("stop-key", "F12", "key that ends the recording")
	frameMS := fs.Int("frame-ms", 500, "interval between frames; inputs also trigger a frame")
	maxSeconds := fs.Int("max-seconds", 600, "maximum recording length")
	countdown := fs.Int("countdown", 3, "seconds before capture starts")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q; quote a window title that contains spaces", fs.Args())
	}
	if *out == "" {
		return fmt.Errorf("record requires -o TAPE_JSON")
	}
	if *maxSeconds < 1 || *maxSeconds > 3600 || *frameMS < 100 || *frameMS > 10000 {
		return fmt.Errorf("max-seconds must be 1–3600 and frame-ms 100–10000")
	}
	if *name == "" {
		*name = tapeNameFromPath(*out)
	}
	if _, e := win32.KeyCode(*stopKey); e != nil {
		return e
	}
	target := &recipe.Recipe{Version: "1.0", Name: "record", Target: recipe.Target{Driver: "win32", Platform: "windows", WindowTitle: *window}}
	target.Defaults()
	var observerRecipe *recipe.Recipe
	if *recipePath != "" {
		r, e := recipe.Load(*recipePath)
		if e != nil {
			return e
		}
		observerRecipe, target = r, r
		if *window == "" {
			*window = r.Target.WindowTitle
		}
	}
	if *window == "" {
		return fmt.Errorf("record requires --window TITLE or --recipe with a window target; a tape without frames cannot yield checkpoints")
	}
	warn := func(s string) { fmt.Fprintln(os.Stderr, s) }
	driver, e := loop.NewDriver(target, c, warn)
	if e != nil {
		return e
	}
	if e = driver.Connect(ctx); e != nil {
		return e
	}
	defer driver.Close()
	recorder, ok := driver.(bridge.InputRecorder)
	if !ok {
		return fmt.Errorf("target driver does not support input recording")
	}
	var observer *loop.Observer
	if observerRecipe != nil {
		if observer, e = loop.NewObserver(observerRecipe, driver); e != nil {
			return e
		}
	}
	writer, e := newTapeWriter(*out)
	if e != nil {
		return e
	}
	fmt.Printf("Recording %s starts in %d s. Focus %q at its reset point, perform the task, then press %s.\n", *name, *countdown, *window, strings.ToUpper(*stopKey))
	for i := *countdown; i > 0; i-- {
		fmt.Println(i)
		if e := bridge.Wait(ctx, time.Second); e != nil {
			return e
		}
	}
	captureCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	recordCtx, stopRecording := context.WithTimeout(ctx, time.Duration(*maxSeconds)*time.Second)
	defer stopRecording()
	start := time.Now()
	poke := make(chan struct{}, 1)
	captureDone := make(chan int)
	go func() {
		captureDone <- captureFrames(captureCtx, driver, observer, writer, start, time.Duration(*frameMS)*time.Millisecond, poke)
	}()
	var events []bridge.InputEvent
	recordingOffset := time.Since(start)
	e = recorder.RecordInput(recordCtx, *stopKey, func(ev bridge.InputEvent) {
		ev.At += recordingOffset
		events = append(events, ev)
		if ev.Kind != "move" {
			select {
			case poke <- struct{}{}:
			default:
			}
		}
	})
	cancel()
	captureErrors := <-captureDone
	if e != nil && !errors.Is(e, context.DeadlineExceeded) && !errors.Is(e, context.Canceled) {
		return e
	}
	steps, dropped := actuator.CompileInputs(events, actuator.RecordOptions{})
	frames, width, height := writer.snapshot()
	if len(frames) == 0 && len(events) == 0 {
		return fmt.Errorf("no input or frames recorded (%d frame captures failed); verify the target is visible and recording has permission", captureErrors)
	}
	tape := recipe.NewTape(*name, *anchor, "human")
	tape.Events, tape.Steps, tape.Frames, tape.Window, tape.Width, tape.Height = events, steps, frames, *window, width, height
	tape.AssignFrameSteps()
	if e := recipe.SaveTape(*out, tape); e != nil {
		return e
	}
	fmt.Printf("Tape written to %s: %d events, %d steps, %d frames", *out, len(events), len(steps), len(frames))
	if dropped > 0 {
		fmt.Printf("; %d events of unknown kind dropped", dropped)
	}
	if captureErrors > 0 {
		fmt.Printf("; %d frame captures failed", captureErrors)
	}
	fmt.Println()
	if len(frames) == 0 {
		return fmt.Errorf("no frames were captured; the tape cannot be compiled into checkpoints")
	}
	return nil
}

// captureFrames stores a frame every interval and shortly after each input,
// with the observer's readings when a recipe was supplied. It returns the
// number of failed captures.
func captureFrames(ctx context.Context, driver bridge.TargetDriver, observer *loop.Observer, writer *tapeWriter, start time.Time, interval time.Duration, poke <-chan struct{}) int {
	failures := 0
	minGap := 120 * time.Millisecond
	var last time.Time
	capture := func() {
		if time.Since(last) < minGap {
			return
		}
		img, _, err := driver.Screencap(ctx)
		if err != nil {
			failures++
			return
		}
		at := time.Since(start)
		var readings map[string]string
		if observer != nil {
			if readings, err = observer.Readings(ctx, img); err != nil {
				failures++
				readings = nil
			}
		}
		if err := writer.add(at, img, readings, -1); err != nil {
			failures++
		}
		last = time.Now()
	}
	capture()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return failures
		case <-ticker.C:
			capture()
		case <-poke:
			// Let the input take effect before looking.
			if err := bridge.Wait(ctx, 150*time.Millisecond); err != nil {
				return failures
			}
			capture()
		}
	}
}
