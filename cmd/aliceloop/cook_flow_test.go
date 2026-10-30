package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/portwatcher/aliceloop/internal/cooktui"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/harness"
	"github.com/portwatcher/aliceloop/pkg/harness/maabackend"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestDryRunThroughTheInteractiveFlow is `aliceloop cook --dry-run` on a
// terminal: the flow's prompt (prefilled) and budget are confirmed with
// Enter on piped keys, and the scripted model cooks the simulator's menu
// chain through Maa until it is verified. It needs the Maa runtime and a
// CJK font, like the dry run itself.
func TestDryRunThroughTheInteractiveFlow(t *testing.T) {
	rt := maaext.DefaultRuntime()
	if err := rt.Load(); err != nil {
		if errors.Is(err, maaext.ErrUnavailable) {
			t.Skipf("MaaFramework runtime not installed: %v", err)
		}
		t.Fatal(err)
	}
	if rt.Resource() == "" {
		t.Skip("no OCR models")
	}
	if _, err := sim.SystemCJKFace(20, os.Getenv("ALICELOOP_TEST_CJK_FONT")); err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	o, done, err := maabackend.DryRun(rt, "", root, harness.DefaultCaps())
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	cfg := cooktui.Config{Dir: o.RecipeDir, Name: "menu_chain", State: harness.DirNew, BudgetUSD: o.Caps.BudgetUSD, DryRun: true, Task: o.TaskBook}
	cfg.Run = dryRunFunc(o, func(w io.Writer, o harness.Options) { io.WriteString(w, "dry run\n") })
	in, w := io.Pipe()
	defer w.Close()
	out := &lockedBuffer{}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	type ended struct {
		r   cooktui.Result
		err error
	}
	result := make(chan ended, 1)
	go func() {
		r, err := cooktui.Run(ctx, cfg, in, out, tea.WithWindowSize(120, 40))
		result <- ended{r, err}
	}()
	wait := func(text string) {
		for !strings.Contains(out.String(), text) {
			if ctx.Err() != nil {
				t.Fatalf("no %q:\n%s", text, out.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	wait("What should the recipe do?")
	io.WriteString(w, "\r")
	wait("Budget in US dollars")
	io.WriteString(w, "\r")
	e := <-result
	if e.err != nil || e.r.Status != harness.StatusVerified {
		t.Fatalf("result %+v: %v\n%s", e.r, e.err, out.String())
	}
	for _, want := range []string{"run_entry", "passed from main", "cook verified"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(o.RecipeDir, harness.RecordFile)); err != nil {
		t.Fatal(err)
	}
}
