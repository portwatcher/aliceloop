package deps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/classifier"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// Standard is what AliceLoop needs to run anything: the MaaFramework
// runtime and the OCR models, where c says they live, and the classifier
// models, optional until a recipe needs one (ForRecipe). The desktop adds
// the webview (internal/desktop).
func Standard(c config.Config) []Dependency {
	return []Dependency{
		&Runtime{Dir: c.RuntimeDir, LibPath: c.MAALibPath},
		&OCR{Dir: c.RuntimeDir, ResourcePath: c.MAAResourcePath},
		&Models{Dir: c.RuntimeDir, ResourcePath: c.MAAResourcePath},
	}
}

// ForRecipe is Standard for a run of a recipe whose classify nodes name
// models: those models are required.
func ForRecipe(c config.Config, models []string) []Dependency {
	list := Standard(c)
	if len(models) > 0 {
		list[2] = &Models{Dir: c.RuntimeDir, ResourcePath: c.MAAResourcePath, Need: models}
	}
	return list
}

// LoadMaa loads the runtime under dir (or the library override names)
// into this process and returns Maa's version: the real loader, which
// Runtime uses unless a test gives it another.
func LoadMaa(dir, override string) (string, error) {
	if err := (maaext.Runtime{RuntimeDir: dir, LibraryPath: override}).Load(); err != nil {
		return "", err
	}
	return maaext.Version(), nil
}

// Runtime is the official MaaFramework release for this platform under
// Dir (~/.aliceloop/runtime), or the library LibPath names
// (maa_lib_path, ALICELOOP_MAA_LIB_PATH), which is checked but never
// installed.
type Runtime struct {
	Dir, LibPath string
	// Client and ReleaseURL replace the GitHub release source (tests).
	Client     maaext.Fetcher
	ReleaseURL string
	// Load proves the library loads and returns its version; nil is
	// LoadMaa.
	Load func(dir, override string) (string, error)
}

const maaURL = "https://github.com/MaaXYZ/MaaFramework/releases"

func (r *Runtime) Check(context.Context) Status {
	st := Status{Name: "maa", Title: "MaaFramework runtime", Required: true, URL: maaURL}
	var lib string
	if r.LibPath != "" {
		path, err := maaext.FindLibrary(r.Dir, r.LibPath)
		if err != nil {
			st.Detail = fmt.Sprintf("%s (from maa_lib_path or ALICELOOP_MAA_LIB_PATH): %v", r.LibPath, err)
			return st
		}
		lib = path
	} else {
		inst, err := maaext.VerifyRuntime(r.Dir)
		if err != nil {
			if os.IsNotExist(err) {
				st.Detail = "not installed"
			} else {
				st.Detail = err.Error()
			}
			return st
		}
		lib = inst.Library
	}
	st.Path = lib
	load := r.Load
	if load == nil {
		load = LoadMaa
	}
	v, err := load(r.Dir, r.LibPath)
	if err != nil {
		st.Detail = "does not load: " + err.Error()
		return st
	}
	st.OK, st.Version = true, v
	return st
}

func (r *Runtime) Install(ctx context.Context, progress func(Progress)) error {
	if st := r.Check(ctx); st.OK {
		return nil
	}
	if r.LibPath != "" {
		return fmt.Errorf("maa_lib_path (or ALICELOOP_MAA_LIB_PATH) names %s: fix or unset it, AliceLoop does not install there", r.LibPath)
	}
	in := maaext.Installer{Client: r.Client, ReleaseURL: r.ReleaseURL, Progress: adapt(progress)}
	if _, err := in.Install(ctx, r.Dir); err != nil {
		return err
	}
	if st := r.Check(ctx); !st.OK {
		return fmt.Errorf("installed, but %s", st.Detail)
	}
	return nil
}

// OCR is the PaddleOCR models under Dir/resource, or the resource
// directory ResourcePath names (maa_resource_path,
// ALICELOOP_MAA_RESOURCE_PATH), which is checked but never installed.
type OCR struct {
	Dir, ResourcePath string
	Client            maaext.Fetcher
	BaseURL           string
}

const ocrURL = "https://github.com/MaaXYZ/MaaCommonAssets/tree/main/OCR"

func (o *OCR) Check(context.Context) Status {
	st := Status{Name: "ocr", Title: "OCR models", Required: true, URL: ocrURL}
	if o.ResourcePath != "" {
		st.Path = o.ResourcePath
		for _, name := range []string{"det.onnx", "rec.onnx", "keys.txt"} {
			if info, err := os.Stat(filepath.Join(o.ResourcePath, "model", "ocr", name)); err != nil || info.Size() == 0 {
				st.Detail = fmt.Sprintf("%s (from maa_resource_path or ALICELOOP_MAA_RESOURCE_PATH) has no model/ocr/%s", o.ResourcePath, name)
				return st
			}
		}
		st.OK, st.Version = true, "custom"
		return st
	}
	st.Path = filepath.Join(o.Dir, "resource")
	if err := maaext.VerifyOCR(o.Dir); err != nil {
		st.Detail = err.Error()
		return st
	}
	st.OK, st.Version = true, maaext.OCRVersion
	return st
}

func (o *OCR) Install(ctx context.Context, progress func(Progress)) error {
	if st := o.Check(ctx); st.OK {
		return nil
	}
	if o.ResourcePath != "" {
		return fmt.Errorf("maa_resource_path (or ALICELOOP_MAA_RESOURCE_PATH) names %s: fix or unset it, AliceLoop does not install there", o.ResourcePath)
	}
	in := maaext.Installer{Client: o.Client, OCRBaseURL: o.BaseURL, Progress: adapt(progress)}
	_, err := in.InstallOCR(ctx, o.Dir)
	return err
}

// Models is the classifier models (pkg/classifier) under Dir/resource, or
// under the resource directory ResourcePath names, which is checked but
// never installed into. With Need it is a recipe's requirement: required,
// and only the models the recipe's classify nodes name; without, it is
// optional and covers every model AliceLoop installs, so doctor and the
// console report and install them.
type Models struct {
	Dir, ResourcePath string
	Need              []string
	Client            maaext.Fetcher
	// Catalog replaces classifier.Models (tests).
	Catalog []classifier.Model
}

func (m *Models) catalog() []classifier.Model {
	if m.Catalog == nil {
		return classifier.Models
	}
	return m.Catalog
}

// models are the table entries checked, and the needed names the table
// lacks.
func (m *Models) models() (known []classifier.Model, unknown []string) {
	if len(m.Need) == 0 {
		return m.catalog(), nil
	}
	for _, name := range m.Need {
		i := slices.IndexFunc(m.catalog(), func(c classifier.Model) bool { return c.Name == name })
		if i < 0 {
			unknown = append(unknown, name)
			continue
		}
		known = append(known, m.catalog()[i])
	}
	return known, unknown
}

func (m *Models) Check(context.Context) Status {
	st := Status{Name: "models", Title: "Classifier models", Required: len(m.Need) > 0}
	known, unknown := m.models()
	res := filepath.Join(m.Dir, "resource")
	if m.ResourcePath != "" {
		res = m.ResourcePath
	}
	st.Path = filepath.Join(res, filepath.FromSlash(classifier.Dir))
	var names, bad []string
	for _, c := range known {
		names = append(names, c.Name)
		if !maaext.ClassifierOK(res, c) {
			bad = append(bad, c.Name)
		}
	}
	if len(known) > 0 {
		st.URL = known[0].Source
	}
	var problems []string
	if len(bad) > 0 {
		problems = append(problems, strings.Join(bad, ", ")+" not installed")
	}
	if len(unknown) > 0 {
		problems = append(problems, strings.Join(unknown, ", ")+" not among the models AliceLoop installs (put NAME.onnx under "+st.Path+")")
	}
	if len(problems) > 0 {
		st.Detail = strings.Join(problems, "; ")
		if m.ResourcePath != "" {
			st.Detail += " (in maa_resource_path or ALICELOOP_MAA_RESOURCE_PATH)"
		}
		return st
	}
	st.OK, st.Version = true, strings.Join(names, ", ")
	if len(names) == 0 {
		st.Version = "none"
	}
	return st
}

func (m *Models) Install(ctx context.Context, progress func(Progress)) error {
	if st := m.Check(ctx); st.OK {
		return nil
	}
	if m.ResourcePath != "" {
		return fmt.Errorf("maa_resource_path (or ALICELOOP_MAA_RESOURCE_PATH) names %s: fix or unset it, AliceLoop does not install there", m.ResourcePath)
	}
	known, unknown := m.models()
	if len(unknown) > 0 {
		return fmt.Errorf("AliceLoop cannot install the classifier model %s", strings.Join(unknown, ", "))
	}
	in := maaext.Installer{Client: m.Client, Classifiers: known, Progress: adapt(progress)}
	_, err := in.InstallClassifiers(ctx, m.Dir)
	return err
}

func adapt(progress func(Progress)) maaext.Progress {
	if progress == nil {
		return nil
	}
	return func(stage, message string, done, total int64) {
		progress(Progress{Stage: stage, Message: message, Done: done, Total: total})
	}
}
