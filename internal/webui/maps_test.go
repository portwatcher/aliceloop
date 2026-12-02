package webui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeMap(t *testing.T, home, name, body string) {
	t.Helper()
	dir := filepath.Join(home, "maps", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "map.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMapsListIsEmptyWithoutTheDirectory(t *testing.T) {
	c := newConsole(t)
	var out struct {
		Maps []mapView `json:"maps"`
		Root string    `json:"root"`
	}
	if code := c.do("GET", "/api/maps", nil, &out); code != 200 || len(out.Maps) != 0 {
		t.Fatalf("%d %+v", code, out)
	}
	if out.Root != filepath.Join(c.home, "maps") {
		t.Fatalf("root %q", out.Root)
	}
}

func TestMapsListsHeadersAndServesTheFile(t *testing.T) {
	c := newConsole(t)
	writeMap(t, c.home, "clione-v2", `{"version":1,"title":"Clione 前段","source":"video 2","stats":{"images":533},"pos":"AAAA"}`)
	writeMap(t, c.home, "broken", `{"title":`)
	// Not maps: a file, a hidden directory, a directory without map.json.
	if err := os.WriteFile(filepath.Join(c.home, "maps", "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeMap(t, c.home, ".hidden", `{"title":"no"}`)
	if err := os.MkdirAll(filepath.Join(c.home, "maps", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out struct {
		Maps []mapView `json:"maps"`
	}
	if code := c.do("GET", "/api/maps", nil, &out); code != 200 || len(out.Maps) != 2 {
		t.Fatalf("%d %+v", code, out)
	}
	byName := map[string]mapView{}
	for _, m := range out.Maps {
		byName[m.Name] = m
	}
	if m := byName["clione-v2"]; m.Title != "Clione 前段" || m.Source != "video 2" || m.Stats["images"] != float64(533) || m.Error != "" {
		t.Fatalf("clione-v2 listed as %+v", m)
	}
	if m := byName["broken"]; m.Error == "" || m.Title != "broken" {
		t.Fatalf("broken listed as %+v", m)
	}
	var body []byte
	if code := c.do("GET", "/api/maps/clione-v2", nil, &body); code != 200 || !strings.Contains(string(body), `"pos":"AAAA"`) {
		t.Fatalf("%d %s", code, body)
	}
}

func TestMapsServesThePointsFile(t *testing.T) {
	c := newConsole(t)
	writeMap(t, c.home, "dense", `{"title":"dense","n":2,"points":"points.bin"}`)
	raw := []byte{1, 0, 2, 0, 3, 0, 4, 0, 5, 0, 6, 0, 10, 20, 30, 40, 50, 60, 0, 1}
	if err := os.WriteFile(filepath.Join(c.home, "maps", "dense", "points.bin"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var body []byte
	if code := c.do("GET", "/api/maps/dense/points", nil, &body); code != 200 || string(body) != string(raw) {
		t.Fatalf("%d %v", code, body)
	}
	if code := c.do("GET", "/api/maps/clione/points", nil, &body); code != 404 {
		t.Fatalf("missing points: %d", code)
	}
}

func TestMapsRejectsBadNames(t *testing.T) {
	c := newConsole(t)
	writeMap(t, c.home, ".hidden", `{"title":"no"}`)
	for path, want := range map[string]int{
		"/api/maps/.hidden":        400,
		"/api/maps/..%2Fsecrets":   400,
		"/api/maps/missing":        404,
		"/api/maps/.hidden/points": 400,
	} {
		var body []byte
		if code := c.do("GET", path, nil, &body); code != want {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
}
