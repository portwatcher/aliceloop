package maaext

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/classifier"
	"github.com/portwatcher/aliceloop/pkg/deps/depstest"
)

const modelPath = "/models/fake_flash.zip"

func classifierInstaller(src *depstest.Source, models ...classifier.Model) Installer {
	if len(models) == 0 {
		models = []classifier.Model{depstest.Classifier()}
	}
	return Installer{Client: src, Classifiers: models}
}

// The model lands where Maa resolves a classify node's model, with the
// resource's pipeline directory; a second installation asks nothing of the
// network, and a resized model is installed again.
func TestInstallClassifiers(t *testing.T) {
	src, root := depstest.New(), t.TempDir()
	m := depstest.Classifier()
	res, err := classifierInstaller(src).InstallClassifiers(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(res, "model", "classify", "fake_flash.onnx"))
	if err != nil || string(b) != depstest.ModelONNX {
		t.Fatalf("model = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(res, "pipeline", "default.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, ".downloads")); !os.IsNotExist(err) {
		t.Fatalf("the archive was kept: %v", err)
	}
	if err := VerifyClassifiers(root, []classifier.Model{m}); err != nil {
		t.Fatal(err)
	}
	if _, err := classifierInstaller(src).InstallClassifiers(context.Background(), root); err != nil || src.Count() != 1 {
		t.Fatalf("second install: %v, %d requests", err, src.Count())
	}
	os.WriteFile(ClassifierPath(res, m), []byte("short"), 0o644)
	if err := VerifyClassifiers(root, []classifier.Model{m}); err == nil || !strings.Contains(err.Error(), "model/classify/fake_flash.onnx") {
		t.Fatalf("a resized model passed: %v", err)
	}
	if _, err := classifierInstaller(src).InstallClassifiers(context.Background(), root); err != nil || src.Count() != 2 {
		t.Fatalf("repair: %v, %d requests", err, src.Count())
	}
	if b, _ := os.ReadFile(ClassifierPath(res, m)); string(b) != depstest.ModelONNX {
		t.Fatalf("repaired model = %q", b)
	}
}

// Install installs the models with IncludeModels, after the runtime.
func TestInstallIncludesModels(t *testing.T) {
	src, root := depstest.New(), t.TempDir()
	in := fakeInstaller(src)
	in.IncludeModels, in.Classifiers = true, []classifier.Model{depstest.Classifier()}
	if _, err := in.Install(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if err := VerifyClassifiers(root, in.Classifiers); err != nil {
		t.Fatal(err)
	}
}

// An archive that breaks off resumes; one that does not match its pinned
// digest is fetched once more, then refused, and nothing is installed.
func TestClassifierDownloadChecks(t *testing.T) {
	fastRetries(t)
	src, root := depstest.New(), t.TempDir()
	src.Cut(modelPath, 100)
	if _, err := classifierInstaller(src).InstallClassifiers(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	reqs := src.Requests()
	if len(reqs) != 2 || reqs[1].Range != "bytes=100-" {
		t.Fatalf("requests = %+v", reqs)
	}

	src, root = depstest.New(), t.TempDir()
	m := depstest.Classifier()
	m.ZipSHA256 = strings.Repeat("0", 64)
	_, err := classifierInstaller(src, m).InstallClassifiers(context.Background(), root)
	if err == nil || !strings.Contains(err.Error(), "archive checksum mismatch") || src.Count() != 2 {
		t.Fatalf("bad digest: %v, %d requests", err, src.Count())
	}
	if _, err := os.Stat(ClassifierPath(filepath.Join(root, "resource"), m)); !os.IsNotExist(err) {
		t.Fatalf("a model was installed: %v", err)
	}
}

// The archive's contents are checked against the table: the model's
// digest, its size bound and the labels.
func TestClassifierContentChecks(t *testing.T) {
	cases := map[string]struct {
		edit func(*classifier.Model)
		want string
	}{
		"model digest": {func(m *classifier.Model) { m.ONNXSHA256 = strings.Repeat("1", 64) }, "model.onnx checksum mismatch"},
		"model size":   {func(m *classifier.Model) { m.ONNXSize = 4 }, "more than 4"},
		"labels":       {func(m *classifier.Model) { m.Labels = []string{"none", "yellow", "red"} }, "labels.csv names [none red yellow]"},
		"no entry":     {func(m *classifier.Model) { m.ONNX = "other.onnx" }, "archive has no other.onnx"},
		"bad name":     {func(m *classifier.Model) { m.Name = "../x" }, "invalid classifier model name"},
		"zip too big":  {func(m *classifier.Model) { m.ZipSize = 10 }, "exceeds the 10 byte limit"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			src, root := depstest.New(), t.TempDir()
			m := depstest.Classifier()
			c.edit(&m)
			_, err := classifierInstaller(src, m).InstallClassifiers(context.Background(), root)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestParseLabels(t *testing.T) {
	got, err := parseLabels([]byte(depstest.ModelLabels))
	if err != nil || strings.Join(got, ",") != "none,red,yellow" {
		t.Fatalf("labels = %v, %v", got, err)
	}
	for _, bad := range []string{"", "idx,label\r\n", "0,a\r\n2,b\r\n", "0,a,b\r\n"} {
		if _, err := parseLabels([]byte(bad)); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}
