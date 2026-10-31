package deps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/classifier"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/deps/depstest"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// A recipe's classify models are required: missing, the run's check
// names them and how to install them; installed, it passes, and the
// optional check of every model passes with them.
func TestModelsARecipeNeeds(t *testing.T) {
	src, dir := depstest.New(), t.TempDir()
	fake := []classifier.Model{depstest.Classifier()}
	need := &Models{Dir: dir, Need: []string{"fake_flash"}, Client: src, Catalog: fake}
	st := need.Check(context.Background())
	if st.OK || !st.Required || st.Detail != "fake_flash not installed" {
		t.Fatalf("check before install = %+v", st)
	}
	err := Missing([]Status{st})
	if err == nil || !strings.Contains(err.Error(), "Classifier models (fake_flash not installed)") || !strings.Contains(err.Error(), "aliceloop runtime install") {
		t.Fatalf("missing = %v", err)
	}
	all := &Models{Dir: dir, Client: src, Catalog: fake}
	if err := all.Install(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "resource", "model", "classify", "fake_flash.onnx"))
	if err != nil || string(b) != depstest.ModelONNX {
		t.Fatalf("installed model = %q, %v", b, err)
	}
	if st := need.Check(context.Background()); !st.OK || st.Version != "fake_flash" {
		t.Fatalf("check after install = %+v", st)
	}
	if st := all.Check(context.Background()); !st.OK || st.Required {
		t.Fatalf("optional check after install = %+v", st)
	}
	n := src.Count()
	if err := need.Install(context.Background(), nil); err != nil || src.Count() != n {
		t.Fatalf("second install: %v, %d requests", err, src.Count()-n)
	}
}

// A model the table lacks cannot be installed: the check says where to
// put it by hand and the installation refuses without a request.
func TestUnknownModel(t *testing.T) {
	src, dir := depstest.New(), t.TempDir()
	m := &Models{Dir: dir, Need: []string{"other"}, Client: src, Catalog: []classifier.Model{depstest.Classifier()}}
	st := m.Check(context.Background())
	if st.OK || !strings.Contains(st.Detail, "other not among the models AliceLoop installs") {
		t.Fatalf("check = %+v", st)
	}
	if err := m.Install(context.Background(), nil); err == nil || src.Count() != 0 {
		t.Fatalf("install = %v, %d requests", err, src.Count())
	}
}

// ForRecipe requires the named models in place of the optional check, and
// a resource override is checked but never installed into.
func TestForRecipeAndOverride(t *testing.T) {
	c := config.Config{RuntimeDir: t.TempDir()}
	if m := Standard(c)[2].(*Models); len(m.Need) != 0 {
		t.Fatalf("standard models = %+v", m)
	}
	if m := ForRecipe(c, nil)[2].(*Models); len(m.Need) != 0 {
		t.Fatalf("a recipe without classify nodes needs %v", m.Need)
	}
	if m := ForRecipe(c, []string{"zzz_flash"})[2].(*Models); m.Need[0] != "zzz_flash" {
		t.Fatalf("recipe models = %+v", m)
	}
	src, res := depstest.New(), t.TempDir()
	fake := depstest.Classifier()
	o := &Models{Dir: t.TempDir(), ResourcePath: res, Need: []string{fake.Name}, Client: src, Catalog: []classifier.Model{fake}}
	if st := o.Check(context.Background()); st.OK || !strings.Contains(st.Detail, "maa_resource_path") {
		t.Fatalf("override check = %+v", st)
	}
	if err := o.Install(context.Background(), nil); err == nil || src.Count() != 0 {
		t.Fatalf("install into an override: %v", err)
	}
	path := maaext.ClassifierPath(res, fake)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(depstest.ModelONNX), 0o644)
	if st := o.Check(context.Background()); !st.OK {
		t.Fatalf("override with the model = %+v", st)
	}
}
