package webui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writeLive(t *testing.T, home, name, file, body string) string {
	t.Helper()
	dir := filepath.Join(home, "maps", name, "live")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, file)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const liveLine = `{"at":"2026-11-05T22:00:00Z","t":%s,"round_ms":204.5,"state":"located","mode":"track","inliers":1811,` +
	`"position":[1,2,3],"forward":[0,0,-1],"yaw_deg":-3.5,"pitch_deg":-15,"route_t":1931.4,"route_offset":0.8,"ms":{"total":181.2}}` + "\n"

func TestMapLiveReadsTheNewestLogOnward(t *testing.T) {
	c := newConsole(t)
	writeMap(t, c.home, "clione-v2", `{"version":1}`)
	var out liveChunk
	if code := c.do("GET", "/api/maps/clione-v2/live", nil, &out); code != 200 || out.File != "" || len(out.Fixes) != 0 {
		t.Fatalf("no session: %d %+v", code, out)
	}
	writeLive(t, c.home, "clione-v2", "locate-20261105-210000.jsonl", strings.Replace(liveLine, "%s", "0", 1))
	lost := `{"t":0.2,"state":"lost","mode":"retrieve","inliers":9,"ms":{"total":350}}` + "\n"
	path := writeLive(t, c.home, "clione-v2", "locate-20261105-220934.jsonl",
		strings.Replace(liveLine, "%s", "0.1", 1)+lost+`{"t":0.3,"state":"loc`)
	if code := c.do("GET", "/api/maps/clione-v2/live", nil, &out); code != 200 {
		t.Fatalf("%d", code)
	}
	if out.File != "locate-20261105-220934.jsonl" || out.Reset || !out.Active || len(out.Fixes) != 2 {
		t.Fatalf("first read %+v", out)
	}
	f := out.Fixes[0]
	if f.State != "located" || f.Inliers != 1811 || len(f.P) != 3 || f.P[2] != 3 || f.F[2] != -1 || f.MS != 181.2 || f.RoundMS != 204.5 || f.RouteT != 1931.4 {
		t.Fatalf("fix %+v", f)
	}
	if g := out.Fixes[1]; g.State != "lost" || g.P != nil || g.MS != 350 {
		t.Fatalf("lost fix %+v", g)
	}
	// The half-written line waits; once it ends it is read from the offset.
	off := out.Offset
	b, _ := os.ReadFile(path)
	if int(off) != len(b)-len(`{"t":0.3,"state":"loc`) {
		t.Fatalf("offset %d of %d", off, len(b))
	}
	if err := os.WriteFile(path, append(b, []byte(`ated","inliers":120,"position":[4,5,6],"forward":[1,0,0]}`+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	q := "/api/maps/clione-v2/live?file=locate-20261105-220934.jsonl&after=" + strconv.FormatInt(off, 10)
	if code := c.do("GET", q, nil, &out); code != 200 || len(out.Fixes) != 1 || out.Fixes[0].T != 0.3 || out.Fixes[0].P[0] != 4 {
		t.Fatalf("second read %d %+v", code, out)
	}
	// A page on an older file starts over on the newest one.
	if code := c.do("GET", "/api/maps/clione-v2/live?file=locate-20261105-210000.jsonl&after=99", nil, &out); code != 200 || !out.Reset || len(out.Fixes) != 3 {
		t.Fatalf("reset %d %+v", code, out)
	}
	for _, bad := range []string{"/api/maps/..%2Fx/live", "/api/maps/clione-v2/live?after=-1", "/api/maps/clione-v2/live?after=x"} {
		if code := c.do("GET", bad, nil, nil); code != 400 && code != 404 {
			t.Fatalf("%s: %d", bad, code)
		}
	}
}
