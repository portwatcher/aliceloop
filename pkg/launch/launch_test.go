package launch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSystem shows windows by call: after the game was started, appear[n]
// is what the n-th search after the start sees (the last one repeats).
type fakeSystem struct {
	mu       sync.Mutex
	before   []Window
	appear   [][]Window
	started  []string
	elevate  []bool
	elevated bool
	startErr error
	searches int
}

func (f *fakeSystem) Windows(string) ([]Window, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.started) == 0 || len(f.appear) == 0 {
		return f.before, nil
	}
	i := min(f.searches, len(f.appear)-1)
	f.searches++
	return f.appear[i], nil
}

func (f *fakeSystem) Start(exe string, elevate bool) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return 0, f.startErr
	}
	f.started, f.elevate = append(f.started, exe), append(f.elevate, elevate)
	return 4242, nil
}

func (f *fakeSystem) Elevated() bool { return f.elevated }

func gameExe(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "YuanShen.exe")
	if err := os.WriteFile(path, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func spec(exe string) Spec {
	return Spec{Executable: exe, WindowTitle: "原神", ProcessName: "YuanShen.exe", Elevated: true, ClientSize: []int{1600, 900},
		Timeout: 500 * time.Millisecond, Poll: time.Millisecond}
}

var game = Window{Handle: 7, Title: "原神", PID: 4242, Process: "YuanShen.exe", Width: 1920, Height: 1080}

func TestEnsureAttachesToARunningGame(t *testing.T) {
	sys := &fakeSystem{before: []Window{{Handle: 3, Title: "原神 - Wiki", Process: "chrome.exe", Width: 1280, Height: 1000}, game}}
	res, err := Ensure(context.Background(), sys, spec(gameExe(t)))
	if err != nil || res.Launched || res.Window.Handle != 7 || len(sys.started) != 0 || !res.Deadline.IsZero() {
		t.Fatalf("res %+v err %v started %v", res, err, sys.started)
	}
}

func TestEnsureStartsTheGameAndWaitsForItsWindow(t *testing.T) {
	splash := game
	splash.Width, splash.Height = 800, 600
	sys := &fakeSystem{appear: [][]Window{nil, {splash}, {splash}, {game}}}
	exe := gameExe(t)
	var log []string
	s := spec(exe)
	s.Log = func(f string, a ...any) { log = append(log, f) }
	res, err := Ensure(context.Background(), sys, s)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Launched || res.PID != 4242 || res.Window.Width != 1920 || res.Deadline.IsZero() {
		t.Fatalf("res %+v", res)
	}
	if len(sys.started) != 1 || sys.started[0] != exe || !sys.elevate[0] {
		t.Fatalf("started %v elevate %v", sys.started, sys.elevate)
	}
	if !strings.Contains(strings.Join(log, "\n"), "administrator") {
		t.Fatalf("no permission notice: %v", log)
	}
}

func TestEnsureStartsPlainlyWhenAlreadyElevatedOrNotNeeded(t *testing.T) {
	for _, tc := range []struct {
		self, game bool
	}{{true, true}, {false, false}} {
		sys := &fakeSystem{elevated: tc.self, appear: [][]Window{{game}}}
		s := spec(gameExe(t))
		s.Elevated = tc.game
		if _, err := Ensure(context.Background(), sys, s); err != nil {
			t.Fatal(err)
		}
		if sys.elevate[0] {
			t.Fatalf("self elevated %v, game elevated %v: asked for elevation", tc.self, tc.game)
		}
	}
}

func TestEnsureRefusals(t *testing.T) {
	other := Window{Title: "原神 - Wiki", Process: "chrome.exe", Width: 1600, Height: 900}
	wrongAspect := game
	wrongAspect.Width, wrongAspect.Height = 1280, 1024
	for name, tc := range map[string]struct {
		sys  *fakeSystem
		spec func(Spec) Spec
		want string
	}{
		"no path":         {&fakeSystem{before: []Window{other}}, func(s Spec) Spec { s.Executable = ""; return s }, "chrome.exe"},
		"missing exe":     {&fakeSystem{}, func(s Spec) Spec { s.Executable += ".missing"; return s }, "game executable"},
		"never appears":   {&fakeSystem{appear: [][]Window{nil}}, func(s Spec) Spec { return s }, "appeared within"},
		"wrong aspect":    {&fakeSystem{before: []Window{wrongAspect}}, func(s Spec) Spec { return s }, "aspect ratio"},
		"start declined":  {&fakeSystem{startErr: os.ErrPermission}, func(s Spec) Spec { return s }, "permission"},
		"no window title": {&fakeSystem{}, func(s Spec) Spec { s.WindowTitle = " "; return s }, "window_title"},
	} {
		_, err := Ensure(context.Background(), tc.sys, tc.spec(spec(gameExe(t))))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

func TestEnsureAcceptsAMinimizedGameAndAnUnreadableProcess(t *testing.T) {
	minimized := Window{Handle: 9, Title: "原神", Process: "YuanShen.exe", Minimized: true}
	unread := Window{Handle: 8, Title: "原神", Width: 1600, Height: 900}
	for _, w := range []Window{minimized, unread} {
		res, err := Ensure(context.Background(), &fakeSystem{before: []Window{w}}, spec(""))
		if err != nil || res.Window.Handle != w.Handle {
			t.Fatalf("%+v: %+v %v", w, res, err)
		}
	}
}

func TestEnsureHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := spec(gameExe(t))
	s.Timeout = time.Minute
	if _, err := Ensure(ctx, &fakeSystem{appear: [][]Window{nil}}, s); err != context.Canceled {
		t.Fatalf("err %v", err)
	}
}

func TestGamesRemembersThePathPerGame(t *testing.T) {
	g := Games{Path: filepath.Join(t.TempDir(), "games.json")}
	if _, err := g.Resolve("genshin_impact", "-"); err == nil || !strings.Contains(err.Error(), "give the game's path once") {
		t.Fatalf("nothing remembered: %v", err)
	}
	exe := gameExe(t)
	got, err := g.Resolve("genshin_impact", exe)
	if err != nil || got != exe {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := g.Resolve("genshin_impact", "-"); err != nil || got != exe {
		t.Fatalf("remembered %q %v", got, err)
	}
	if _, err := g.Resolve("zenless_zone_zero", "-"); err == nil {
		t.Fatal("another game reused the path")
	}
	if _, err := g.Resolve("genshin_impact", exe+".missing"); err == nil {
		t.Fatal("a missing executable was remembered")
	}
	if got, _ := g.Remembered("genshin_impact"); got != exe {
		t.Fatalf("a refused path replaced the remembered one: %q", got)
	}
}
