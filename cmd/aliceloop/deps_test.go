package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/classifier"
	"github.com/portwatcher/aliceloop/pkg/deps"
	"github.com/portwatcher/aliceloop/pkg/deps/depstest"
)

func fakeLoad(string, string) (string, error) { return "v9.9.9", nil }

func fakeList(src *depstest.Source, dir string) []deps.Dependency {
	return []deps.Dependency{
		&deps.Runtime{Dir: dir, Client: src, ReleaseURL: depstest.ReleaseURL, Load: fakeLoad},
		&deps.OCR{Dir: dir, Client: src, BaseURL: depstest.OCRBaseURL},
		&deps.Models{Dir: dir, Client: src, Catalog: []classifier.Model{depstest.Classifier()}},
		deps.Func{CheckFunc: func(context.Context) deps.Status {
			return deps.Status{Name: "webview", Title: "WebView2 Runtime", Manual: true, Detail: "not installed; the console runs in the browser instead"}
		}},
	}
}

// doctor prints the same checks the console's gate shows: missing on an
// empty home, then OK with the version once `runtime install` ran, which
// a second time downloads nothing.
func TestDoctorAndRuntimeInstallShareTheChecks(t *testing.T) {
	src, dir := depstest.New(), t.TempDir()
	var out bytes.Buffer
	doctorDeps(context.Background(), &out, fakeList(src, dir))
	for _, want := range []string{"MaaFramework runtime\tMISSING\tnot installed; run aliceloop runtime install", "OCR models\tMISSING\tmissing or damaged", "Classifier models\tOPTIONAL\tfake_flash not installed; run aliceloop runtime install", "WebView2 Runtime\tOPTIONAL\tnot installed"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doctor without the runtime lacks %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	if err := installRuntime(context.Background(), &out, dir, true, true, fakeList(src, dir)[:3]); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "MaaFramework installed:") || !strings.Contains(out.String(), "100% of") {
		t.Fatalf("runtime install printed:\n%s", out.String())
	}
	n := src.Count()
	out.Reset()
	if err := installRuntime(context.Background(), &out, dir, true, true, fakeList(src, dir)[:3]); err != nil {
		t.Fatal(err)
	}
	if src.Count() != n || !strings.Contains(out.String(), "MaaFramework runtime v9.9.9 already installed") {
		t.Fatalf("second install: %d requests, printed:\n%s", src.Count()-n, out.String())
	}

	out.Reset()
	doctorDeps(context.Background(), &out, fakeList(src, dir))
	for _, want := range []string{"MaaFramework runtime\tOK\tv9.9.9 (", "loaded through maa-framework-go", "OCR models\tOK\tPaddleOCR v4 zh_cn (", "Classifier models\tOK\tfake_flash ("} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("doctor with the runtime lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRuntimeInstallAndDoctorReportPendingRestart(t *testing.T) {
	calls := 0
	d := deps.Func{
		CheckFunc: func(context.Context) deps.Status {
			return deps.Status{Name: "interception", Title: "Windows input driver", Required: true, RestartRequired: true, Detail: "restart Windows"}
		},
		InstallFunc: func(context.Context, func(deps.Progress)) error { calls++; return nil },
	}
	var out bytes.Buffer
	if err := installRuntime(context.Background(), &out, t.TempDir(), true, true, []deps.Dependency{d}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 || !strings.Contains(out.String(), "restart Windows") {
		t.Fatalf("reinstalled pending driver: %d %q", calls, out.String())
	}
	out.Reset()
	doctorDeps(context.Background(), &out, []deps.Dependency{d})
	if !strings.Contains(out.String(), "\tRESTART\t") || strings.Contains(out.String(), "runtime install") {
		t.Fatalf("doctor: %s", out.String())
	}
}
