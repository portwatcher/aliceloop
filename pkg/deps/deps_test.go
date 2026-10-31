package deps

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps/depstest"
)

// stubLoad stands in for loading the native library: it reads the fake
// library's bytes, so a check proves the file is the installed one.
func stubLoad(dir, override string) (string, error) {
	inst, err := os.ReadFile(filepath.Join(dir, depstest.Tag, "bin", depstest.Library()))
	if err != nil {
		return "", err
	}
	return "fake " + string(inst), nil
}

func fakeDeps(src *depstest.Source, dir string) []Dependency {
	return []Dependency{
		&Runtime{Dir: dir, Client: src, ReleaseURL: depstest.ReleaseURL, Load: stubLoad},
		&OCR{Dir: dir, Client: src, BaseURL: depstest.OCRBaseURL},
	}
}

// recorder keeps every state a manager published.
type recorder struct {
	mu     sync.Mutex
	states []State
}

func (r *recorder) record(st State) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, st)
}

func (r *recorder) sawInstalling() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range r.states {
		if st.Installing {
			return true
		}
	}
	return false
}

func TestCheckOnAnEmptyHome(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".aliceloop", "runtime")
	m := NewManager(Standard(config.Config{RuntimeDir: dir})...)
	st := m.Check(context.Background())
	if st.Ready || len(st.Deps) != 3 {
		t.Fatalf("state = %+v", st)
	}
	for _, d := range st.Deps {
		// The classifier models are optional until a recipe needs one.
		if d.OK || d.Required != (d.Name != "models") || d.Detail == "" {
			t.Fatalf("%s = %+v", d.Name, d)
		}
	}
	if st.Deps[0].Detail != "not installed" {
		t.Fatalf("runtime detail = %q", st.Deps[0].Detail)
	}
	if got := strings.Join(st.Missing(), ", "); got != "MaaFramework runtime, OCR models" {
		t.Fatalf("missing = %q", got)
	}
}

// The console's start: everything missing is installed and the state
// says so; a second start (a new manager, as after a restart) checks,
// finds everything, installs nothing and never reports installing.
func TestManagerInstallsOnceThenNothing(t *testing.T) {
	src, dir := depstest.New(), t.TempDir()
	m := NewManager(fakeDeps(src, dir)...)
	var rec recorder
	m.OnChange = rec.record
	<-m.Install(context.Background())
	st := m.State()
	if !st.Ready || st.Installing || st.Error != "" || st.Progress != nil {
		t.Fatalf("after install: %+v", st)
	}
	if st.Deps[0].Version != "fake "+depstest.LibraryContent {
		t.Fatalf("runtime version = %q", st.Deps[0].Version)
	}
	if !rec.sawInstalling() {
		t.Fatal("the installation never published installing")
	}
	sawBytes := false
	for _, s := range rec.states {
		if s.Progress != nil && s.Progress.Dep == "maa" && s.Progress.Stage == "download" && s.Progress.Total > 0 {
			sawBytes = true
		}
	}
	if !sawBytes {
		t.Fatal("no download progress with a total was published")
	}
	n := src.Count()

	again := NewManager(fakeDeps(src, dir)...)
	var rec2 recorder
	again.OnChange = rec2.record
	<-again.Install(context.Background())
	if src.Count() != n {
		t.Fatalf("the second start made %d requests", src.Count()-n)
	}
	if rec2.sawInstalling() || !again.State().Ready {
		t.Fatalf("second start: %+v", again.State())
	}
}

// Calls while an installation runs join it.
func TestInstallJoins(t *testing.T) {
	release := make(chan struct{})
	calls := 0
	present := false
	d := Func{
		CheckFunc: func(context.Context) Status { return Status{Name: "x", Title: "X", Required: true, OK: present} },
		InstallFunc: func(context.Context, func(Progress)) error {
			calls++
			<-release
			present = true
			return nil
		},
	}
	m := NewManager(d)
	a := m.Install(context.Background())
	for m.Running() == nil || !m.State().Installing {
		// The installation sets installing before it calls InstallFunc.
		runtime.Gosched()
	}
	b := m.Install(context.Background())
	if a != b {
		t.Fatal("a second call started another installation")
	}
	close(release)
	<-a
	if calls != 1 || !m.State().Ready {
		t.Fatalf("calls = %d, state %+v", calls, m.State())
	}
}

// A failed installation keeps the gate with its error; the next one, the
// source recovered, lifts it.
func TestFailedInstallKeepsTheError(t *testing.T) {
	src, dir := depstest.New(), t.TempDir()
	src.Fail("/release", 404)
	m := NewManager(fakeDeps(src, dir)...)
	<-m.Install(context.Background())
	st := m.State()
	if st.Ready || st.Installing || !strings.Contains(st.Error, "HTTP 404") {
		t.Fatalf("after a failed install: %+v", st)
	}
	if ok, _ := m.Ready(context.Background()); ok {
		t.Fatal("ready after a failed install")
	}
	<-m.Install(context.Background())
	if st := m.State(); !st.Ready || st.Error != "" {
		t.Fatalf("after the retry: %+v", st)
	}
}

// Overrides are checked, never installed into.
func TestOverridesAreNotInstalled(t *testing.T) {
	src := depstest.New()
	missing := filepath.Join(t.TempDir(), "nowhere")
	r := &Runtime{Dir: t.TempDir(), LibPath: missing, Client: src, ReleaseURL: depstest.ReleaseURL, Load: stubLoad}
	if st := r.Check(context.Background()); st.OK || !strings.Contains(st.Detail, "ALICELOOP_MAA_LIB_PATH") {
		t.Fatalf("check = %+v", st)
	}
	if err := r.Install(context.Background(), nil); err == nil || src.Count() != 0 {
		t.Fatalf("install into an override: %v, %d requests", err, src.Count())
	}
	o := &OCR{Dir: t.TempDir(), ResourcePath: missing, Client: src}
	if err := o.Install(context.Background(), nil); err == nil || src.Count() != 0 {
		t.Fatalf("install into a resource override: %v", err)
	}
}
