package harness

import (
	"context"
	"os/exec"
	"path/filepath"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Launcher starts a game. ExecLauncher is the minimal one this phase
// ships; phase 2a's pkg/launch (elevation, an already running process,
// waiting for the window) replaces it.
type Launcher interface {
	Launch(ctx context.Context, exe string, game recipe.Game) (pid int, err error)
}

// ExecLauncher starts the executable without arguments in its own
// directory and does not wait for it. An elevated game fails to start from
// an unelevated process; the owner starts it then.
type ExecLauncher struct{}

func (ExecLauncher) Launch(_ context.Context, exe string, _ recipe.Game) (int, error) {
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	pid := cmd.Process.Pid
	go cmd.Wait()
	return pid, nil
}

// NoLauncher pretends to start a game that is already running, such as
// the simulator.
type NoLauncher struct{}

func (NoLauncher) Launch(context.Context, string, recipe.Game) (int, error) { return 0, nil }
