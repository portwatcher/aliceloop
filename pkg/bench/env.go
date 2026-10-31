package bench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/maaext"
	"golang.org/x/image/font"
)

// ErrPrerequisite marks what the bench needs and the machine lacks: the
// Maa runtime, its OCR models or a CJK font. It is not a failed benchmark.
var ErrPrerequisite = errors.New("bench prerequisite missing")

// Prerequisites loads the Maa runtime and finds a CJK font; what is
// missing comes back wrapped in ErrPrerequisite.
func Prerequisites(rt maaext.Runtime, fontPath string) (sim.FaceFunc, error) {
	var errs []error
	if err := rt.Load(); err != nil {
		errs = append(errs, fmt.Errorf("the Maa runtime: %w (aliceloop runtime install)", err))
	} else if rt.Resource() == "" {
		errs = append(errs, errors.New("Maa's OCR models (aliceloop runtime install)"))
	}
	if _, err := sim.SystemCJKFace(sim.MenuFontSize, fontPath); err != nil {
		errs = append(errs, fmt.Errorf("a CJK font: %w", err))
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("%w: %w", ErrPrerequisite, errors.Join(errs...))
	}
	faces := map[float64]font.Face{}
	return func(size float64) (font.Face, error) {
		// Runs are sequential, and a face is only drawn with by the world
		// it was built for, one capture at a time.
		if f, ok := faces[size]; ok {
			return f, nil
		}
		f, err := sim.SystemCJKFace(size, fontPath)
		if err == nil {
			faces[size] = f
		}
		return f, err
	}, nil
}

// ToolInfo is the running AliceLoop: version, the commit it was built
// from (or, for go run and tests, the checkout's HEAD) and Go's version.
func ToolInfo(version string) Tool {
	t := Tool{Version: version, Commit: "unknown", Go: runtime.Version()}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				t.Commit = s.Value
			case "vcs.modified":
				t.Dirty = s.Value == "true"
			}
		}
	}
	if t.Commit == "unknown" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "git", "rev-parse", "HEAD").Output(); err == nil {
			t.Commit = strings.TrimSpace(string(out))
			status, err := exec.CommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=no").Output()
			t.Dirty = err == nil && len(strings.TrimSpace(string(status))) > 0
		}
	}
	return t
}

// HostInfo is the machine.
func HostInfo() Host {
	name, _ := os.Hostname()
	return Host{Name: name, OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU()}
}

// ShortCommit is the commit's first seven characters.
func (t Tool) ShortCommit() string {
	if len(t.Commit) > 7 {
		return t.Commit[:7]
	}
	return t.Commit
}
