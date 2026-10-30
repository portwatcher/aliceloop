package cooktui

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

// known is a file system holding exactly these paths.
func known(paths ...string) func(string) (string, bool) {
	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	return func(p string) (string, bool) { return p, set[p] }
}

func TestPastedPaths(t *testing.T) {
	home, _ := os.UserHomeDir()
	team := filepath.FromSlash("C:/Users/me/team.md")
	tilde := filepath.Join(home, "/recipes/zzz_daily")
	fs := known(`C:\My Games\shot 1.png`, team, tilde, "a/x.md", "b/y.png", "zzz_daily", filepath.FromSlash("/home/me/r.json"))
	for in, want := range map[string][]string{
		`"C:\My Games\shot 1.png"`:         {`C:\My Games\shot 1.png`},
		`'C:\My Games\shot 1.png'`:         {`C:\My Games\shot 1.png`},
		"file:///C:/Users/me/team.md":      {team},
		"file://localhost/home/me/r.json":  {filepath.FromSlash("/home/me/r.json")},
		"~/recipes/zzz_daily":              {tilde},
		"a/x.md b/y.png":                   {"a/x.md", "b/y.png"},
		"a/x.md\nb/y.png\n":                {"a/x.md", "b/y.png"},
		"zzz_daily":                        {"zzz_daily"},
		"spend the resin and/or condensed": nil,
		"look at a/x.md please":            nil,
		"a/x.md missing/z.md":              nil,
		"zzz_daily a/x.md":                 nil,
		"file://server/share/x.md":         nil,
		"":                                 nil,
	} {
		if got := pastedPaths(in, fs); !reflect.DeepEqual(got, want) {
			t.Errorf("pastedPaths(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTypedPaths(t *testing.T) {
	fs := known("./team.md", `C:\My Games\shot.png`, "zzz_daily", "b/y.png")
	for _, c := range []struct {
		in, rest string
		paths    []string
	}{
		{"Use ./team.md and change the route", "Use and change the route", []string{"./team.md"}},
		{`Liyue please "C:\My Games\shot.png"`, "Liyue please", []string{`C:\My Games\shot.png`}},
		{"spend the resin and/or condensed", "spend the resin and/or condensed", nil},
		{"derive zzz_daily with the new team", "derive zzz_daily with the new team", nil},
		{"line one\nsee b/y.png\nline three", "line one\nsee\nline three", []string{"b/y.png"}},
	} {
		rest, paths := typedPaths(c.in, fs)
		if rest != c.rest || !reflect.DeepEqual(paths, c.paths) {
			t.Errorf("typedPaths(%q) = %q %q, want %q %q", c.in, rest, paths, c.rest, c.paths)
		}
	}
}

func TestTokensKeepOffsetsAndEscapes(t *testing.T) {
	ts := tokens(`see "a b/c.md" now`)
	if len(ts) != 3 || ts[1].text != "a b/c.md" || !ts[1].quoted || `see "a b/c.md" now`[ts[1].start:ts[1].end] != `"a b/c.md"` {
		t.Fatalf("tokens %+v", ts)
	}
	if runtime.GOOS != "windows" {
		if ts := tokens(`/Users/me/My\ Game/x.md`); len(ts) != 1 || ts[0].text != "/Users/me/My Game/x.md" {
			t.Fatalf("escaped space %+v", ts)
		}
	}
}

func TestMSYSPathsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("MSYS paths are a Windows matter")
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "team.md")
	os.WriteFile(f, nil, 0o600)
	msys := "/" + string(f[0]+'a'-'A') + filepath.ToSlash(f[2:])
	if got, ok := statPath(msys); !ok || !sameFile(got, f) {
		t.Fatalf("statPath(%q) = %q %v", msys, got, ok)
	}
}

func sameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(ia, ib)
}
