package recipe

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Resolve finds a recipe given as `run` and a cook's attachments take it: a
// directory, a .zip (unpacked to a temporary directory that cleanup
// removes) or the name of a recipe installed in lib.
func Resolve(arg string, lib Library) (dir string, cleanup func(), err error) {
	none := func() {}
	if strings.EqualFold(filepath.Ext(arg), ".zip") {
		tmp, err := os.MkdirTemp("", "aliceloop-recipe-")
		if err != nil {
			return "", none, err
		}
		cleanup := func() { os.RemoveAll(tmp) }
		dir := filepath.Join(tmp, "recipe")
		if _, err := Unpack(arg, dir); err != nil {
			cleanup()
			return "", none, err
		}
		return dir, cleanup, nil
	}
	if st, err := os.Stat(arg); err == nil && st.IsDir() {
		return arg, none, nil
	}
	if dir, ok := lib.Dir(arg); ok {
		return dir, none, nil
	}
	return "", none, fmt.Errorf("recipe %q is not a directory, a .zip or an installed recipe (aliceloop recipe list)", arg)
}

// CopyTo copies the recipe's own files (Files) into dir and, when name
// differs from the recipe's, renames it there: recipe.json gets the new
// name and the pipeline is regenerated as pipeline/<name>.json. The copy is
// checked with Load. dir must not hold a recipe.json already.
func (l *Loaded) CopyTo(dir, name string) (*Loaded, error) {
	if _, err := os.Stat(filepath.Join(dir, ManifestFile)); err == nil {
		return nil, fmt.Errorf("%s already holds a %s", dir, ManifestFile)
	}
	files, err := Files(l)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := copyFile(filepath.Join(l.Dir, filepath.FromSlash(f)), filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			return nil, err
		}
	}
	if name != "" && name != l.Name {
		r := l.Recipe
		r.Name = name
		if err := r.Validate(); err != nil {
			return nil, err
		}
		if err := r.Write(dir); err != nil {
			return nil, err
		}
		if err := os.Remove(filepath.Join(dir, "pipeline", l.Name+".json")); err != nil {
			return nil, err
		}
	}
	return Load(dir)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
