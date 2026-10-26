package bettergi

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixtureRoutes(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	root := filepath.Join("testdata", "scripts", "repo", "pathing")
	err := filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && !strings.Contains(p, "损坏") {
			out[p], err = os.ReadFile(p)
		}
		return err
	})
	if err != nil || len(out) < 5 {
		t.Fatalf("fixtures: %d files, %v", len(out), err)
	}
	return out
}

func TestWithFrameRoundTripsTheBetterGIFile(t *testing.T) {
	for p, raw := range fixtureRoutes(t) {
		out, err := WithFrame(raw, "map.json")
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		var orig, framed map[string]any
		if err := json.Unmarshal(bytes.TrimPrefix(raw, utf8BOM), &orig); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(bytes.TrimPrefix(out, utf8BOM), &framed); err != nil {
			t.Fatalf("%s: framed file is not JSON: %v", p, err)
		}
		if framed[FrameKey] != "map.json" {
			t.Fatalf("%s: frame = %v", p, framed[FrameKey])
		}
		delete(framed, FrameKey)
		if !reflect.DeepEqual(orig, framed) {
			t.Fatalf("%s: fields changed besides frame", p)
		}
		// Byte-lossless: dropping the inserted text restores the file,
		// including a BOM and CRLF line endings.
		inserted := []byte("\n  \"frame\": \"map.json\",")
		if !bytes.Equal(bytes.Replace(out, inserted, nil, 1), raw) {
			t.Fatalf("%s: bytes outside the frame field changed", p)
		}
	}
	if _, err := WithFrame([]byte(`{"frame": "x", "positions": []}`), "map.json"); err == nil {
		t.Fatal("an existing frame field must not be overwritten")
	}
	if out, err := WithFrame([]byte(`{}`), "map.json"); err != nil || string(out) != "{\n  \"frame\": \"map.json\"}" {
		t.Fatalf("empty object: %q, %v", out, err)
	}
}

func TestConvertKeepsCoordinatesAndPlansTeleports(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "scripts", "repo", "pathing", "锄地", "测试怪", "02-测试怪-璃月-混合.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRoute(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.MapName() != "Teyvat" || r.AutoPick() || r.Info.BGIVersion != "0.52.0" {
		t.Fatalf("info: %+v", r.Info)
	}
	route, steps := Convert("bgi.test", r, TeyvatFrameID)
	if route.Frame != TeyvatFrameID || route.Units != FrameUnits || len(route.Waypoints) != 9 {
		t.Fatalf("route: %+v", route)
	}
	w := route.Waypoints[1]
	if w.ID != "p2" || w.X != -1210 || w.Y != -810 || w.Move != "dash" || w.Action != "" {
		t.Fatalf("waypoint 2: %+v", w)
	}
	if a := route.Waypoints[4].Action; a != ActionNodeName("combat_script", "wait(0.2)") || !validNodeName(a) {
		t.Fatalf("action node %q", a)
	}
	want := []Step{
		{Kind: StepTeleport, Waypoints: []string{"p1"}},
		{Kind: StepNavigate, Waypoints: []string{"p2", "p3", "p4", "p5", "p6"}, Targets: []string{"p4"}},
		{Kind: StepOrientation, Waypoints: []string{"p7"}},
		{Kind: StepNavigate, Waypoints: []string{"p8", "p9"}, Targets: []string{"p9"}},
	}
	if !reflect.DeepEqual(steps, want) {
		t.Fatalf("steps:\n%+v\nwant\n%+v", steps, want)
	}
	// Outside the frame the coordinates stay in BetterGI's own units.
	off, _ := Convert("bgi.off", r, "")
	if off.Frame != "" || off.Waypoints[1].X != 1210 {
		t.Fatalf("unframed route: %+v", off.Waypoints[1])
	}
}

func TestActionNodeNames(t *testing.T) {
	if n := ActionNodeName("fight", ""); n != "BetterGI.fight" {
		t.Fatal(n)
	}
	a, b := ActionNodeName("combat_script", "e"), ActionNodeName("combat_script", "q")
	if a == b || !strings.HasPrefix(a, "BetterGI.combat_script.") || len(a) != len("BetterGI.combat_script.")+8 {
		t.Fatalf("%s %s", a, b)
	}
	if n := ActionNodeName("中文动作", ""); !validNodeName(n) {
		t.Fatalf("non-ASCII action gave %q", n)
	}
	if ActionNodeName("", "x") != "" {
		t.Fatal("no action must name no node")
	}
}
