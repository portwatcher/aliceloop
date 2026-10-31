package deps

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/maaext"
)

type inputSource struct {
	data     []byte
	requests int
}

func (s *inputSource) Do(*http.Request) (*http.Response, error) {
	s.requests++
	return &http.Response{StatusCode: 200, ContentLength: int64(len(s.data)), Body: io.NopCloser(bytes.NewReader(s.data))}, nil
}

type inputMachine struct {
	inputProbe
	calls   int
	failure error
	payload []byte
}

func (s *inputMachine) probe(context.Context) (inputProbe, error) { return s.inputProbe, nil }
func (s *inputMachine) install(_ context.Context, path string) error {
	s.calls++
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, s.payload) {
		return errors.New("unverified installer reached elevation")
	}
	if s.failure != nil {
		return s.failure
	}
	s.Registered = true
	os.Remove(path)
	return nil
}

func inputFixture(t *testing.T) (*inputSource, inputRelease, []byte) {
	t.Helper()
	payload := []byte("fixture Windows installer")
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	f, err := z.Create(inputInstallerEntry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	a, b := sha256.Sum256(archive.Bytes()), sha256.Sum256(payload)
	return &inputSource{data: archive.Bytes()}, inputRelease{url: "https://fixture.invalid/Interception.zip", archiveSHA: hex.EncodeToString(a[:]), installerSHA: hex.EncodeToString(b[:])}, payload
}

// Exercise the real installer and receipt handling through Manager's startup
// path; only the network and Windows system operations are stand-ins.
type inputDependency struct {
	dir     string
	system  inputSystem
	client  maaext.Fetcher
	release inputRelease
}

func (d inputDependency) Check(ctx context.Context) Status {
	return checkInterception(ctx, d.dir, d.system)
}
func (d inputDependency) Install(ctx context.Context, p func(Progress)) error {
	return installInterception(ctx, d.dir, d.system, d.client, d.release, p)
}

func TestStartupInputInstallIsIdempotentAcrossRestart(t *testing.T) {
	src, release, payload := inputFixture(t)
	system := &inputMachine{inputProbe: inputProbe{Boot: "boot A"}, payload: payload}
	d := inputDependency{t.TempDir(), system, src, release}
	otherReady := false
	other := Func{
		CheckFunc:   func(context.Context) Status { return Status{Name: "other", Required: true, OK: otherReady} },
		InstallFunc: func(context.Context, func(Progress)) error { otherReady = true; return nil },
	}
	m := NewManager(d, other)
	<-m.Install(context.Background())
	st := m.State()
	if system.calls != 1 || src.requests != 1 || st.Ready || st.Installing || st.Error != "" || !st.Deps[0].RestartRequired || !otherReady {
		t.Fatalf("startup: %+v; installs %d requests %d", st, system.calls, src.requests)
	}
	if err := Missing(st.Deps); err == nil || !strings.Contains(err.Error(), "restart Windows") || strings.Contains(err.Error(), "runtime install") {
		t.Fatalf("restart instructions: %v", err)
	}
	again := NewManager(d, other)
	var rec recorder
	again.OnChange = rec.record
	<-again.Install(context.Background())
	if system.calls != 1 || src.requests != 1 || !again.State().Deps[0].RestartRequired || rec.sawInstalling() {
		t.Fatal("startup reinstalled while waiting for reboot")
	}
	// A reboot that did not make the driver usable is actionable, not an
	// infinite reboot/install loop (blocked driver or absent hardware).
	system.Boot = "boot B"
	<-again.Install(context.Background())
	st = again.State()
	if st.Ready || st.Deps[0].RestartRequired || !st.Deps[0].Manual || system.calls != 1 || src.requests != 1 {
		t.Fatalf("unusable after reboot: %+v", st)
	}
	system.Ready = true
	<-again.Install(context.Background())
	if !again.State().Ready || system.calls != 1 || src.requests != 1 {
		t.Fatal("ready driver was reinstalled")
	}
}

func TestInputInstallerRejectsUntrustedPayloadsBeforeElevation(t *testing.T) {
	for _, which := range []string{"archive", "installer"} {
		t.Run(which, func(t *testing.T) {
			src, release, payload := inputFixture(t)
			if which == "archive" {
				release.archiveSHA = strings.Repeat("0", 64)
			} else {
				release.installerSHA = strings.Repeat("0", 64)
			}
			system := &inputMachine{inputProbe: inputProbe{Boot: "boot A"}, payload: payload}
			err := installInterception(context.Background(), t.TempDir(), system, src, release, nil)
			if err == nil || !strings.Contains(err.Error(), "checksum mismatch") || system.calls != 0 {
				t.Fatalf("%v; elevated %d times", err, system.calls)
			}
		})
	}
}

func TestInputInstallDeclineAndCancelDoNotClaimSuccess(t *testing.T) {
	src, release, payload := inputFixture(t)
	declined := errors.New("Windows administrator permission was declined")
	system := &inputMachine{inputProbe: inputProbe{Boot: "boot A"}, payload: payload, failure: declined}
	d := inputDependency{t.TempDir(), system, src, release}
	m := NewManager(d)
	<-m.Install(context.Background())
	if st := m.State(); st.Ready || st.Deps[0].RestartRequired || !strings.Contains(st.Error, declined.Error()) {
		t.Fatalf("decline: %+v", st)
	}
	// A retry reuses the verified download, then waits for the actual reboot.
	system.failure = nil
	<-m.Install(context.Background())
	if st := m.State(); st.Ready || st.Error != "" || !st.Deps[0].RestartRequired || system.calls != 2 || src.requests != 1 {
		t.Fatalf("retry: %+v", st)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := src.requests
	fresh := &inputMachine{inputProbe: inputProbe{Boot: "boot A"}}
	if err := installInterception(ctx, t.TempDir(), fresh, src, release, nil); !errors.Is(err, context.Canceled) || fresh.calls != 0 || src.requests != before {
		t.Fatalf("canceled install: %v", err)
	}
}
