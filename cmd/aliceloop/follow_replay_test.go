package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"

	"github.com/portwatcher/aliceloop/pkg/calib"
)

// routeMap writes a map directory whose route bends for 45 units over 30 s
// of video, the camera looking where it goes.
func routeMap(t *testing.T) (string, []map3d.RoutePose) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bend")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var rows [][]float64
	var route []map3d.RoutePose
	at := func(u float64) (x, z float64) { return 12 * math.Sin(math.Pi*u), -40 * u }
	for i := 0; i <= 300; i++ {
		u := float64(i) / 300
		x, z := at(u)
		x1, z1 := at(math.Min(1, u+0.004))
		x0, z0 := at(math.Max(0, u-0.004))
		l := math.Hypot(x1-x0, z1-z0)
		fx, fz := (x1-x0)/l, (z1-z0)/l
		rows = append(rows, []float64{1900 + 30*u, x, 0, z, fx, 0, fz, 0})
		route = append(route, map3d.RoutePose{T: 1900 + 30*u, Position: [3]float64{x, 0, z}, Forward: [3]float64{fx, 0, fz}})
	}
	raw, _ := json.Marshal(map[string]any{"version": 2, "route": rows})
	if err := os.WriteFile(filepath.Join(dir, "map.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, route
}

// recordedRun writes a run directory as a live follow run does: run.json
// and a timeline of the fixes and the input, here from a simulated run.
func recordedRun(t *testing.T, route []map3d.RoutePose, withPose bool) (string, string) {
	t.Helper()
	info := followRunInfo{Map: "bend", From: 1900, YawPx: 5, PitchPx: 6, Adapt: true}
	track, err := follow.NewTrack(route, nil, 0.25)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := follow.New(track, info.gains(), info.params(false))
	var rec follow.Record
	if res, err := follow.Simulate(track, f, info.gains(), follow.SimOptions{Arm: 3, PaceRatio: 1.4, Record: &rec}); err != nil || !res.Arrived {
		t.Fatalf("the run to record: %+v, %v", res, err)
	}
	dir := t.TempDir()
	if err := writeRecord(dir, info, rec); err != nil {
		t.Fatal(err)
	}
	live, err := map3d.OpenLiveLog("", filepath.Join(dir, "live.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range rec.Fixes {
		_ = live.Write(map3d.LiveRow{At: x.At, Source: "follow", Fix: x.Fix})
	}
	live.Close()
	if !withPose { // a timeline from before the fixes kept their pose
		raw, _ := os.ReadFile(filepath.Join(dir, "timeline.jsonl"))
		var lines []string
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			delete(row, "pos")
			delete(row, "view")
			out, _ := json.Marshal(row)
			lines = append(lines, string(out))
		}
		if err := os.WriteFile(filepath.Join(dir, "timeline.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	info.Live = filepath.Join(dir, "live.jsonl")
	if err := writeRunInfo(dir, info); err != nil {
		t.Fatal(err)
	}
	return dir, info.Live
}

func TestFollowReplayScoresARecordedRun(t *testing.T) {
	mapDir, route := routeMap(t)
	run, _ := recordedRun(t, route, true)
	var out bytes.Buffer
	if err := followCommand(context.Background(), []string{mapDir, "--replay", run}, config.Config{}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	text := out.String()
	for _, want := range []string{"as recorded", "one every 1 s", "one in 7 wrong", "0 believed", "2s", "5s", "gains 5.0 and 6.0"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the score lacks %q:\n%s", want, text)
		}
	}
	// the row "as recorded": fed, set aside, then the progress error's median, 90th percentile and maximum
	var fed, aside int
	var p50, p90, pmax float64
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "as recorded") {
			if _, err := fmt.Sscan(strings.TrimPrefix(line, "as recorded"), &fed, &aside, &p50, &p90, &pmax); err != nil {
				t.Fatalf("%q: %v", line, err)
			}
		}
	}
	if fed < 50 || p90 > 1.5 || pmax > 4 {
		t.Fatalf("as recorded: %d fixes fed, progress error %.2f / %.2f / %.2f\n%s", fed, p50, p90, pmax, text)
	}
}

// A timeline from before fixes kept their pose is replayed with the map's
// live log of the run; without it the command says what it needs.
func TestFollowReplayTakesPosesFromTheLiveLog(t *testing.T) {
	mapDir, route := routeMap(t)
	run, live := recordedRun(t, route, false)
	var out bytes.Buffer
	if err := followCommand(context.Background(), []string{mapDir, "--replay", run}, config.Config{}, &out); err != nil {
		t.Fatalf("with run.json naming the live log: %v\n%s", err, out.String())
	}
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	err := followCommand(context.Background(), []string{mapDir, "--replay", run}, config.Config{}, &out)
	if err == nil {
		t.Fatal("a timeline without poses and no live log replayed")
	}
	// and a run from before run.json needs its settings
	if err := os.Remove(filepath.Join(run, "run.json")); err != nil {
		t.Fatal(err)
	}
	if err := followCommand(context.Background(), []string{mapDir, "--replay", run}, config.Config{}, &out); err == nil || !strings.Contains(err.Error(), "run.json") {
		t.Fatalf("no run.json and no gains: %v", err)
	}
}

func TestFollowSimulateWalksTheMapsRoute(t *testing.T) {
	mapDir, _ := routeMap(t)
	var out bytes.Buffer
	args := []string{mapDir, "--simulate", "--from", "1900", "--yaw-px", "5", "--pitch-px", "6", "--sim-arm", "3", "--sim-pace", "1.3", "--sim-gain-error", "0.2"}
	if err := followCommand(context.Background(), args, config.Config{}, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "arrived true") || !strings.Contains(out.String(), "pace x1.30") {
		t.Fatal(out.String())
	}
	// the map blind over a third of the route, and the leg not told: the simulated run does not arrive
	out.Reset()
	err := followCommand(context.Background(), append(args, "--sim-blind", "1910:1920"), config.Config{}, &out)
	if err == nil || !strings.Contains(err.Error(), "did not arrive") {
		t.Fatalf("an undeclared blind third: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := followCommand(context.Background(), append(args, "--sim-blind", "1910:1920", "--blind", "1909:1921"), config.Config{}, &out); err != nil {
		t.Fatalf("declared: %v\n%s", err, out.String())
	}
	// a simulated run written as a follow run replays like one
	run := filepath.Join(t.TempDir(), "run")
	out.Reset()
	if err := followCommand(context.Background(), append(args, "--sim-record", run), config.Config{}, &out); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := followCommand(context.Background(), []string{mapDir, "--replay", run}, config.Config{}, &out); err != nil || !strings.Contains(out.String(), "as recorded") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	// the replay says how far behind the actor the run's camera hung
	if !strings.Contains(out.String(), "camera arm:") {
		t.Fatal(out.String())
	}
}

// --game takes the gains not given on the command line from the game's
// calibration profile.
func TestFollowTakesTheGainsFromTheProfile(t *testing.T) {
	mapDir, _ := routeMap(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	var out bytes.Buffer
	args := []string{mapDir, "--simulate", "--from", "1900", "--game", "aion2"}
	if err := followCommand(context.Background(), args, config.Config{}, &out); err == nil || !strings.Contains(err.Error(), "--save aion2") {
		t.Fatalf("no profile: %v", err)
	}
	if _, err := calib.Save("", calib.Profile{Game: "aion2", YawPxPerDegree: 5, PitchPxPerDegree: 6}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := followCommand(context.Background(), args, config.Config{}, &out); err != nil || !strings.Contains(out.String(), "arrived true") {
		t.Fatalf("%v\n%s", err, out.String())
	}
}
