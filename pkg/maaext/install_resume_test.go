package maaext

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/deps/depstest"
)

func fastRetries(t *testing.T) {
	old := retryDelay
	retryDelay = func(int) time.Duration { return 0 }
	t.Cleanup(func() { retryDelay = old })
}

func fakeInstaller(src *depstest.Source) Installer {
	return Installer{Client: src, ReleaseURL: depstest.ReleaseURL, OCRBaseURL: depstest.OCRBaseURL, IncludeOCR: true}
}

// An installation writes a manifest that lists its files; a second one
// with everything in place asks nothing of the network.
func TestInstallIsIdempotent(t *testing.T) {
	src, root := depstest.New(), t.TempDir()
	path, err := fakeInstaller(src).Install(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != depstest.LibraryContent {
		t.Fatalf("library = %q", b)
	}
	if n := src.Count(); n != 5 {
		t.Fatalf("first install made %d requests, want 5 (release, archive, three models): %v", n, src.Requests())
	}
	inst, err := VerifyRuntime(root)
	if err != nil || inst.Version != depstest.Tag || inst.Library != path {
		t.Fatalf("VerifyRuntime = %+v, %v", inst, err)
	}
	if err := VerifyOCR(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".downloads", depstest.AssetName())); !os.IsNotExist(err) {
		t.Fatalf("the archive was kept after the install: %v", err)
	}
	if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if n := src.Count(); n != 5 {
		t.Fatalf("second install made %d more requests", n-5)
	}
}

// A download that breaks resumes from where it stopped.
func TestDownloadResumesAfterABreak(t *testing.T) {
	fastRetries(t)
	src, root := depstest.New(), t.TempDir()
	asset := "/assets/" + depstest.AssetName()
	src.Cut(asset, int64(len(src.Asset())/2))
	if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	var ranges []string
	for _, r := range src.Requests() {
		if r.Path == asset {
			ranges = append(ranges, r.Range)
		}
	}
	if len(ranges) != 2 || ranges[0] != "" || ranges[1] != fmt.Sprintf("bytes=%d-", len(src.Asset())/2) {
		t.Fatalf("archive requests' ranges = %q, want a full one then the rest", ranges)
	}
}

// A truncated archive left by an earlier, killed installation is resumed;
// a corrupt one fails the release's checksum and is fetched again whole.
func TestRepairTruncatedAndCorruptArchive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		part   func(asset []byte) []byte
		ranges []string
	}{
		{"truncated", func(a []byte) []byte { return a[:len(a)/2] }, []string{"bytes=%d-"}},
		{"corrupt", func(a []byte) []byte { return append([]byte("garbage!"), a[8:len(a)/2]...) }, []string{"bytes=%d-", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, root := depstest.New(), t.TempDir()
			part := tc.part(src.Asset())
			dl := filepath.Join(root, ".downloads", depstest.AssetName()+".part")
			os.MkdirAll(filepath.Dir(dl), 0o700)
			if err := os.WriteFile(dl, part, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range src.Requests() {
				if r.Path == "/assets/"+depstest.AssetName() {
					got = append(got, r.Range)
				}
			}
			if len(got) != len(tc.ranges) || got[0] == "" {
				t.Fatalf("archive requests' ranges = %q, want %q", got, tc.ranges)
			}
			if len(got) == 2 && got[1] != "" {
				t.Fatalf("the corrupt archive was not fetched again whole: %q", got)
			}
			if _, err := VerifyRuntime(root); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A file missing from the installed runtime, or a manifest that no longer
// parses, fails the check, and the next install repairs it.
func TestRepairDamagedRuntime(t *testing.T) {
	for _, damage := range []func(root string){
		func(root string) { os.Remove(filepath.Join(root, depstest.Tag, "bin", "MaaToolkit.data")) },
		func(root string) { os.WriteFile(filepath.Join(root, manifestFile), []byte("{not json"), 0o600) },
	} {
		src, root := depstest.New(), t.TempDir()
		if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
			t.Fatal(err)
		}
		damage(root)
		if _, err := VerifyRuntime(root); err == nil {
			t.Fatal("the damaged runtime passed its check")
		}
		if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyRuntime(root); err != nil {
			t.Fatalf("not repaired: %v", err)
		}
		if old, _ := filepath.Glob(filepath.Join(root, ".install-*")); len(old) > 0 {
			t.Fatalf("stages left behind: %v", old)
		}
	}
}

// A download that keeps failing ends the installation with an error and
// selects nothing: no manifest, and no half-written runtime.
func TestFailedDownloadLeavesNoManifest(t *testing.T) {
	fastRetries(t)
	src, root := depstest.New(), t.TempDir()
	asset := "/assets/" + depstest.AssetName()
	src.Fail(asset, 500, -1, 503, 500)
	if _, err := fakeInstaller(src).Install(context.Background(), root); err == nil {
		t.Fatal("the failed download installed")
	}
	if _, err := os.Stat(filepath.Join(root, manifestFile)); !os.IsNotExist(err) {
		t.Fatalf("a manifest was written: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, depstest.Tag)); !os.IsNotExist(err) {
		t.Fatalf("a runtime directory was written: %v", err)
	}
	// The source recovers: the next install succeeds.
	if _, err := fakeInstaller(src).Install(context.Background(), root); err != nil {
		t.Fatal(err)
	}
}

// A deleted or emptied OCR model is downloaded again, alone.
func TestRepairOCRModel(t *testing.T) {
	src, root := depstest.New(), t.TempDir()
	if _, err := fakeInstaller(src).InstallOCR(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "resource", "model", "ocr", "rec.onnx"))
	os.WriteFile(filepath.Join(root, "resource", "model", "ocr", "keys.txt"), []byte("short"), 0o600)
	if err := VerifyOCR(root); err == nil {
		t.Fatal("the damaged models passed their check")
	}
	before := src.Count()
	if _, err := fakeInstaller(src).InstallOCR(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if n := src.Count() - before; n != 2 {
		t.Fatalf("the repair made %d requests, want 2", n)
	}
	if err := VerifyOCR(root); err != nil {
		t.Fatal(err)
	}
}
