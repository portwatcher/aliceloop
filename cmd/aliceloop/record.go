package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/actuator"
	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/bridge/win32"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// record captures a human walking a route once, from a deterministic reset
// point such as a teleport landing, and saves it in the same format a traced
// run produces. The recipe supplies the acceptance observation; a recording
// alone never proves arrival.
func record(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("record", flag.ContinueOnError)
	out := fs.String("o", "", "output route JSON")
	name := fs.String("name", "", "route name (default: output file name)")
	anchor := fs.String("anchor", "", "reset point description, such as the teleport waypoint")
	stopKey := fs.String("stop-key", "F12", "key that ends the recording")
	maxSeconds := fs.Int("max-seconds", 600, "maximum recording length")
	countdown := fs.Int("countdown", 3, "seconds before capture starts")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if *out == "" {
		return fmt.Errorf("record requires -o ROUTE_JSON")
	}
	if *maxSeconds < 1 || *maxSeconds > 3600 {
		return fmt.Errorf("max-seconds must be 1–3600")
	}
	if *name == "" {
		*name = routeNameFromPath(*out)
	}
	if _, e := win32.KeyCode(*stopKey); e != nil {
		return e
	}
	fmt.Printf("Recording %s starts in %d s. Focus the game at its reset point, perform the route, then press %s.\n", *name, *countdown, strings.ToUpper(*stopKey))
	for i := *countdown; i > 0; i-- {
		fmt.Println(i)
		if e := bridge.Wait(ctx, time.Second); e != nil {
			return e
		}
	}
	captureCtx, cancel := context.WithTimeout(ctx, time.Duration(*maxSeconds)*time.Second)
	defer cancel()
	var events []bridge.InputEvent
	e := win32.RecordInput(captureCtx, *stopKey, func(ev bridge.InputEvent) { events = append(events, ev) })
	if e != nil && !errors.Is(e, context.DeadlineExceeded) {
		return e
	}
	steps, dropped := actuator.CompileRoute(events, actuator.RecordOptions{})
	if len(steps) == 0 {
		return fmt.Errorf("no input captured")
	}
	if e := recipe.SaveRouteFile(*out, recipe.NewRouteFile(*name, *anchor, "human", steps)); e != nil {
		return e
	}
	fmt.Printf("Route written to %s: %d events, %d steps", *out, len(events), len(steps))
	if dropped > 0 {
		fmt.Printf("; %d wheel events dropped (no wheel primitive)", dropped)
	}
	fmt.Println()
	return nil
}

func routeNameFromPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(strings.TrimSuffix(base, filepath.Ext(base)), ".route")
}

// routeTrace collects the inputs a run executed so an exploration that
// reached its target can be kept as a replayable route.
type routeTrace struct {
	mu    sync.Mutex
	steps []recipe.Step
}

func (t *routeTrace) add(s recipe.Step) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.steps = append(t.steps, s)
}

func (t *routeTrace) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.steps)
}

func (t *routeTrace) save(path, name string) error {
	t.mu.Lock()
	steps := append([]recipe.Step(nil), t.steps...)
	t.mu.Unlock()
	if len(steps) == 0 {
		return fmt.Errorf("no inputs were executed")
	}
	if name == "" {
		name = routeNameFromPath(path)
	}
	return recipe.SaveRouteFile(path, recipe.NewRouteFile(name, "", "run", steps))
}
