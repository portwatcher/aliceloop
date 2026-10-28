package harness

import (
	"path/filepath"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/launch"
)

// A path ask_exe_dir stores is the one `run - RECIPE` resolves.
func TestGameStoreSharesRunsFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "games.json")
	exe := filepath.Join(t.TempDir(), "Game.exe")
	if err := (&GameStore{Path: path}).Set("zenless_zone_zero", exe); err != nil {
		t.Fatal(err)
	}
	if got, err := (launch.Games{Path: path}).Remembered("zenless_zone_zero"); err != nil || got != exe {
		t.Fatalf("run reads %q %v", got, err)
	}
	if got, err := (&GameStore{Path: path}).Get("zenless_zone_zero"); err != nil || got != exe {
		t.Fatalf("build reads %q %v", got, err)
	}
}
