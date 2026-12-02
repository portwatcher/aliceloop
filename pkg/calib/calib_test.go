package calib

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileRoundTrips(t *testing.T) {
	dir := t.TempDir()
	if p, ok, err := Load(dir, "aion2"); err != nil || ok || p.Game != "aion2" {
		t.Fatalf("no profile yet: %+v %v %v", p, ok, err)
	}
	p := Profile{Game: "aion2", YawPxPerDegree: 7.2, PitchPxPerDegree: 13.6, HFOVDeg: 74.8, CameraArm: map[string]float64{"clione-v2": 7}}
	p.Note("yaw_px_per_degree", "calibrate 2026-11-07")
	path, err := Save(dir, p)
	if err != nil || path != filepath.Join(dir, "aion2.json") {
		t.Fatalf("%s %v", path, err)
	}
	got, ok, err := Load(dir, "aion2")
	if err != nil || !ok || got.YawPxPerDegree != 7.2 || got.Arm("clione-v2") != 7 || got.Arm("other") != 0 || got.Updated.IsZero() ||
		got.Notes["yaw_px_per_degree"] == "" {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
}

func TestProfileIsChecked(t *testing.T) {
	dir := t.TempDir()
	for name, p := range map[string]Profile{
		"game id":  {Game: "../x"},
		"gains":    {Game: "g", YawPxPerDegree: -1},
		"hfov_deg": {Game: "g", HFOVDeg: 200},
		"arm":      {Game: "g", CameraArm: map[string]float64{"m": 0}},
	} {
		if _, err := Save(dir, p); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "zzz.json"), []byte(`{"game": "genshin"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir, "zzz"); err == nil || !strings.Contains(err.Error(), "genshin") {
		t.Fatalf("another game's profile: %v", err)
	}
}
