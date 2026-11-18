package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"github.com/portwatcher/aliceloop/pkg/map3d"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/runrecipe"
	"github.com/portwatcher/aliceloop/pkg/sight"
)

// run --queue keeps one controller connection (one UAC approval
// for an elevated game) alive and runs the sequences posted to a
// directory as request files, one after another, until a request asks
// it to stop.

const queueResultSuffix = ".result.json"

// queueRequest is a request file, <name>.json in the queue directory.
// Entries use the --entry NAME[:TIMEOUT] syntax.
type queueRequest struct {
	Entries       []string `json:"entries"`
	StopOnBlocker bool     `json:"stop_on_blocker"`
	// StopApp terminates the game after the entries and ends the queue.
	StopApp bool `json:"stop_app"`
	// Quit ends the queue after the entries, leaving the game running.
	Quit bool `json:"quit"`
}

// queueResult is written as <name>.result.json before the request file
// is deleted.
type queueResult struct {
	Request queueRequest      `json:"request"`
	Reports []agent.RunReport `json:"reports"`
	Error   string            `json:"error,omitempty"`
	Started string            `json:"started"`
	Ended   string            `json:"ended"`
}

// controllerError marks a sequence error the queue cannot recover from:
// the session never opened, or the controller lost its connection.
type controllerError struct{ err error }

func (e controllerError) Error() string { return e.err.Error() }
func (e controllerError) Unwrap() error { return e.err }

// parseQueueRequest decodes a request file and the syntax of its entries;
// checkEntries validates them against the recipe.
func parseQueueRequest(raw []byte) (queueRequest, []maaext.Entry, error) {
	var req queueRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		return req, nil, fmt.Errorf("request: %w", err)
	}
	var entries entryFlag
	for _, spec := range req.Entries {
		if err := entries.Set(spec); err != nil {
			return req, nil, err
		}
	}
	if len(entries) == 0 && !req.StopApp && !req.Quit {
		return req, nil, errors.New("request has no entries, stop_app or quit")
	}
	return req, entries, nil
}

// recipeQueue watches Dir for request files and runs them in filename
// order. Run and StopApp are the only steps that touch the target.
type recipeQueue struct {
	Dir     string
	Load    func() (*recipe.Loaded, error)
	Timeout time.Duration
	Run     func(ctx context.Context, l *recipe.Loaded, entries []maaext.Entry, stopOnBlocker bool) ([]agent.RunReport, error)
	StopApp func(ctx context.Context) error
	Poll    time.Duration
	Out     io.Writer

	done map[string]bool
}

// Serve polls until a stop_app or quit request ran (nil, unless stopping
// the game failed), the context ends, or an unrecoverable error.
func (q *recipeQueue) Serve(ctx context.Context) error {
	poll := q.Poll
	if poll <= 0 {
		poll = time.Second
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		names, err := q.pending()
		if err != nil {
			return err
		}
		for _, name := range names {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			exit, err := q.handle(ctx, name)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || exit {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// pending lists the request files not yet handled. A request whose result
// file already exists (left from an earlier process) is skipped.
func (q *recipeQueue) pending() ([]string, error) {
	if q.done == nil {
		q.done = map[string]bool{}
	}
	files, err := os.ReadDir(q.Dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, queueResultSuffix) || q.done[name] {
			continue
		}
		if _, err := os.Stat(q.resultPath(name)); err == nil {
			q.done[name] = true
			fmt.Fprintf(q.Out, "queue %s: %s exists, skipped\n", name, filepath.Base(q.resultPath(name)))
			continue
		}
		names = append(names, name)
	}
	return names, nil
}

func (q *recipeQueue) resultPath(name string) string {
	return filepath.Join(q.Dir, strings.TrimSuffix(name, ".json")+queueResultSuffix)
}

// handle runs one request, writes its result and deletes it. exit is true
// after a valid stop_app or quit request; err is unrecoverable.
func (q *recipeQueue) handle(ctx context.Context, name string) (exit bool, err error) {
	q.done[name] = true
	path := filepath.Join(q.Dir, name)
	res := queueResult{Started: time.Now().Format(time.RFC3339)}
	var entries []maaext.Entry
	raw, err := os.ReadFile(path)
	if err == nil {
		res.Request, entries, err = parseQueueRequest(raw)
	}
	var l *recipe.Loaded
	if err == nil && len(entries) > 0 {
		// Reloaded per request, so data fixes between requests apply.
		if l, err = q.Load(); err == nil {
			_, err = checkEntries(l, entries, q.Timeout)
		}
	}
	var fatal error
	if err == nil {
		exit = res.Request.StopApp || res.Request.Quit
		if len(entries) > 0 {
			res.Reports, err = q.Run(ctx, l, entries, res.Request.StopOnBlocker)
			if errors.As(err, new(controllerError)) {
				fatal = err
			}
			err = errors.Join(err, sequenceFailure(entries, res.Reports))
		}
		if res.Request.StopApp && fatal == nil {
			if stopErr := q.StopApp(ctx); stopErr != nil {
				fatal = fmt.Errorf("stop_app: %w", stopErr)
				err = errors.Join(err, fatal)
			}
		}
	}
	if res.Reports == nil {
		res.Reports = []agent.RunReport{}
	}
	if err != nil {
		res.Error = err.Error()
	}
	res.Ended = time.Now().Format(time.RFC3339)
	status := "passed"
	switch {
	case len(res.Reports) > 0 && !res.Reports[len(res.Reports)-1].Success:
		status = "failed at " + entries[len(res.Reports)-1].Name
	case err != nil:
		status = "failed: " + strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	fmt.Fprintf(q.Out, "queue %s: %d entries, %s\n", name, len(entries), status)
	out, jerr := json.MarshalIndent(res, "", "  ")
	if jerr == nil {
		jerr = os.WriteFile(q.resultPath(name), append(out, '\n'), 0o644)
	}
	if jerr != nil {
		return exit, errors.Join(fatal, fmt.Errorf("queue %s: result: %w", name, jerr))
	}
	fmt.Fprintf(q.Out, "result: %s\n", q.resultPath(name))
	if rerr := os.Remove(path); rerr != nil {
		// pending's done set still keeps it from running twice.
		fmt.Fprintf(q.Out, "queue %s: %v\n", name, rerr)
	}
	return exit, fatal
}

// queueSetup is what run --queue needs besides the initial sequence.
type queueSetup struct {
	Dir, Root     string
	Timeout       time.Duration
	StopOnBlocker bool
	Runtime       maaext.Runtime
	Load          func() (*recipe.Loaded, error)
	Factory       func(context.Context) (maa.CustomController, *maa.Controller, error)
	Fallback      *runrecipe.Fallback
	// ModelPython runs the model service of map3d legs (config
	// model_python); it starts on the first such leg and stays for the queue.
	ModelPython string
}

// serveQueue runs the initial entries, if any, then the queue, all through
// one cached custom controller living as long as ctx (the process).
func serveQueue(ctx context.Context, s queueSetup, l *recipe.Loaded, entries []maaext.Entry) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	cache := &controllerCache{New: s.Factory, Life: ctx}
	defer cache.Close()
	pool := map3d.NewPool(s.ModelPython)
	defer pool.Close()
	eyes := sight.NewPool(s.ModelPython)
	defer eyes.Close()
	run := func(ctx context.Context, l *recipe.Loaded, entries []maaext.Entry, stopOnBlocker bool) ([]agent.RunReport, error) {
		var total time.Duration
		for _, e := range entries {
			total += e.Timeout
		}
		rctx, cancel := context.WithTimeout(ctx, total)
		defer cancel()
		reports, err := newRunner(s.Runtime, cache.Get, stopOnBlocker, s.Fallback, pool, eyes).RunSequence(rctx, l, entries, evidenceRuns(s.Root, l.Name))
		if err != nil && (len(reports) == 0 || !cache.Connected()) {
			err = controllerError{err}
		}
		return reports, err
	}
	if len(entries) > 0 {
		reports, err := run(ctx, l, entries, s.StopOnBlocker)
		if err := printSequence(entries, reports, err); err != nil {
			fmt.Fprintln(os.Stderr, err)
		} else {
			fmt.Println("run passed")
		}
		if errors.As(err, new(controllerError)) {
			return err
		}
	}
	fmt.Printf("queue: watching %s\n", s.Dir)
	q := &recipeQueue{Dir: s.Dir, Load: s.Load, Timeout: s.Timeout, Run: run, StopApp: cache.StopTarget, Out: os.Stdout}
	return q.Serve(ctx)
}

// controllerCache hands every session the same custom controller, created
// once with the long-lived context, so the driver (and its elevated
// helper) stays connected between sessions. A Maa controller dies with
// its session, so it is created anew each time.
type controllerCache struct {
	New    func(context.Context) (maa.CustomController, *maa.Controller, error)
	Life   context.Context
	custom maa.CustomController
}

func (c *controllerCache) Get(context.Context) (maa.CustomController, *maa.Controller, error) {
	if c.custom != nil {
		return c.custom, nil, nil
	}
	custom, ctrl, err := c.New(c.Life)
	if err != nil {
		return nil, nil, err
	}
	if custom != nil {
		c.custom = custom
		return custom, nil, nil
	}
	return nil, ctrl, nil
}

// Connected is false only for a driver controller that lost (or never
// made) its connection after a session used it.
func (c *controllerCache) Connected() bool {
	dc, ok := c.custom.(*maaext.DriverController)
	return !ok || dc.Connected()
}

// StopTarget terminates the game through the driver controller,
// connecting it first when no sequence ran yet.
func (c *controllerCache) StopTarget(ctx context.Context) error {
	custom, ctrl, err := c.Get(ctx)
	if err != nil {
		return err
	}
	if ctrl != nil {
		_ = ctrl.Destroy()
	}
	dc, ok := custom.(*maaext.DriverController)
	if !ok {
		return errors.New("stop_app needs the Windows driver")
	}
	if !dc.Connected() && !dc.Connect() {
		return fmt.Errorf("connect: %w", dc.LastError())
	}
	return dc.StopTarget(ctx)
}

// Close ends the driver's connection, the elevated helper included.
func (c *controllerCache) Close() {
	if dc, ok := c.custom.(*maaext.DriverController); ok {
		if err := dc.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "driver close:", err)
		}
	}
}
