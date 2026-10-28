package recipe

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExamplesPackInstallListRemove runs both live-verified examples
// through the library: packed with exactly their recipe files, installed,
// listed, refused a second install without force, replaced with it, removed.
func TestExamplesPackInstallListRemove(t *testing.T) {
	lib := Library{Root: filepath.Join(t.TempDir(), "recipes")}
	for _, name := range []string{"zzz_daily", "genshin_daily"} {
		src := filepath.Join("..", "..", "examples", name)
		archive := filepath.Join(t.TempDir(), name+".zip")
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		l, err := Pack(src, f)
		if cerr := f.Close(); err != nil || cerr != nil {
			t.Fatal(err, cerr)
		}
		members := zipNames(t, archive)
		for _, m := range members {
			if strings.HasPrefix(m, "gen/") || strings.Contains(m, "__pycache__") {
				t.Fatalf("%s packed %s", name, m)
			}
		}
		if want := 2 + len(l.Attachments); name == "genshin_daily" && len(members) != want {
			t.Fatalf("%s members %v, want %d", name, members, want)
		}
		in, err := lib.Install(archive, false)
		if err != nil {
			t.Fatal(err)
		}
		if in.Err != nil || in.Recipe.Name != l.Name || in.InstalledAt.IsZero() || in.Source == "" || in.Dir != filepath.Join(lib.Root, name) {
			t.Fatalf("installed %+v", in)
		}
		if n := countFiles(t, in.Dir); n != len(members)+1 {
			t.Fatalf("%s: %d files installed for %d members and the install record", name, n, len(members))
		}
		if _, err := lib.Install(archive, false); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("second install: %v", err)
		}
		if _, err := lib.Install(archive, true); err != nil {
			t.Fatal(err)
		}
		// An installed recipe packs to the same members (the record stays out).
		var again bytes.Buffer
		if _, err := Pack(in.Dir, &again); err != nil {
			t.Fatal(err)
		}
		if got := zipNamesOf(t, again.Bytes()); strings.Join(got, ",") != strings.Join(members, ",") {
			t.Fatalf("repacked %v, want %v", got, members)
		}
	}
	list, err := lib.List()
	if err != nil || len(list) != 2 || list[0].Name != "genshin_daily" || list[1].Recipe.Game.WindowTitle != "ZenlessZoneZero" {
		t.Fatalf("list %+v %v", list, err)
	}
	if dir, ok := lib.Dir("zzz_daily"); !ok || dir != list[1].Dir {
		t.Fatalf("dir %q %v", dir, ok)
	}
	if err := lib.Remove("zzz_daily"); err != nil {
		t.Fatal(err)
	}
	if err := lib.Remove("zzz_daily"); err == nil {
		t.Fatal("removed twice")
	}
	for _, bad := range []string{"..", ".", "../genshin_daily", ""} {
		if _, ok := lib.Dir(bad); ok {
			t.Fatalf("%q resolved", bad)
		}
		if err := lib.Remove(bad); err == nil {
			t.Fatalf("removed %q", bad)
		}
	}
	if list, _ := lib.List(); len(list) != 1 {
		t.Fatalf("after remove: %+v", list)
	}
}

// TestUnpackRefusesUnsafeArchives: nothing outside the target directory,
// no special files, nothing that is not part of the recipe.
func TestUnpackRefusesUnsafeArchives(t *testing.T) {
	var good bytes.Buffer
	if _, err := Pack(filepath.Join("..", "..", "examples", "zzz_daily"), &good); err != nil {
		t.Fatal(err)
	}
	base := zipEntries(t, good.Bytes())
	for name, extra := range map[string]zipEntry{
		"parent":      {name: "../evil.txt", data: "x"},
		"nested":      {name: "image/../../evil.txt", data: "x"},
		"absolute":    {name: "/etc/evil", data: "x"},
		"drive":       {name: "C:/evil", data: "x"},
		"backslash":   {name: `image\..\..\evil`, data: "x"},
		"dot":         {name: "./recipe.json", data: "x"},
		"symlink":     {name: "image/link.png", data: "../../evil", mode: fs.ModeSymlink | 0o777},
		"not recipe":  {name: "gen/generate.py", data: "print()"},
		"evidence":    {name: "runs/x/events.jsonl", data: "{}"},
		"duplicate":   {name: "recipe.json", data: "{}"},
		"empty name":  {name: "", data: "x"},
		"other entry": {name: "pipeline/other.json", data: "{}"},
	} {
		archive := writeZip(t, append(append([]zipEntry(nil), base...), extra))
		dir := filepath.Join(t.TempDir(), "out")
		if _, err := Unpack(archive, dir); err == nil {
			t.Errorf("%s: unpacked", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.txt")); err == nil {
			t.Fatalf("%s: wrote outside the target", name)
		}
	}
	// A zipped folder is accepted with its one wrapping directory removed.
	var wrapped []zipEntry
	for _, e := range base {
		e.name = "zzz_daily/" + e.name
		wrapped = append(wrapped, e)
	}
	l, err := Unpack(writeZip(t, wrapped), filepath.Join(t.TempDir(), "out"))
	if err != nil || l.Name != "zzz_daily" {
		t.Fatalf("wrapped: %v", err)
	}
	if _, err := Unpack(writeZip(t, base[1:]), filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("unpacked an archive without its pipeline or manifest")
	}
}

type zipEntry struct {
	name, data string
	mode       fs.FileMode
}

func zipEntries(t *testing.T, data []byte) []zipEntry {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out []zipEntry
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		_, err = b.ReadFrom(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, zipEntry{name: f.Name, data: b.String()})
	}
	return out
}

func writeZip(t *testing.T, entries []zipEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "r.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func zipNames(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return zipNamesOf(t, data)
}

func zipNamesOf(t *testing.T, data []byte) []string {
	var out []string
	for _, e := range zipEntries(t, data) {
		out = append(out, e.name)
	}
	return out
}

func countFiles(t *testing.T, dir string) int {
	n := 0
	if err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}
