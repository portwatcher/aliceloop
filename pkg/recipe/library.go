package recipe

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Library is the directory of installed recipes (~/.aliceloop/recipes).
// Each recipe is installed under its own name, which `run` and `recipe
// remove` take: a recipe's name is unique per library, and two recipes of
// one name are refused instead of silently coexisting under different game
// prefixes.
type Library struct {
	Root string
}

// installRecord sits beside an installed recipe; Pack never includes it.
const installRecord = ".aliceloop-install.json"

type installInfo struct {
	InstalledAt string `json:"installed_at"`
	Source      string `json:"source"`
}

// Installed is one recipe of the library. Err is set when it no longer
// loads.
type Installed struct {
	Name        string
	Dir         string
	Recipe      *Loaded
	InstalledAt time.Time
	Source      string
	Err         error
}

// Install unpacks archive, checks it with Load, and places it at Root/<name>,
// refusing to replace an installed recipe of that name without force.
func (lib Library) Install(archive string, force bool) (*Installed, error) {
	if err := os.MkdirAll(lib.Root, 0o755); err != nil {
		return nil, err
	}
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	staging := filepath.Join(lib.Root, ".staging-"+hex.EncodeToString(random[:]))
	defer os.RemoveAll(staging)
	l, err := Unpack(archive, staging)
	if err != nil {
		return nil, err
	}
	if err := libraryName(l.Name); err != nil {
		return nil, err
	}
	dir := filepath.Join(lib.Root, l.Name)
	if _, err := os.Stat(dir); err == nil {
		if !force {
			return nil, fmt.Errorf("recipe %s is installed already (%s); pass --force to replace it", l.Name, dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			return nil, err
		}
	}
	abs, err := filepath.Abs(archive)
	if err != nil {
		abs = archive
	}
	info := installInfo{InstalledAt: time.Now().UTC().Format(time.RFC3339), Source: abs}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err == nil {
		err = os.WriteFile(filepath.Join(staging, installRecord), append(raw, '\n'), 0o644)
	}
	if err != nil {
		return nil, err
	}
	if err := os.Rename(staging, dir); err != nil {
		return nil, err
	}
	return lib.load(l.Name), nil
}

// Dir is the directory of an installed recipe, if name is one.
func (lib Library) Dir(name string) (string, bool) {
	if libraryName(name) != nil {
		return "", false
	}
	dir := filepath.Join(lib.Root, name)
	if _, err := os.Stat(filepath.Join(dir, ManifestFile)); err != nil {
		return "", false
	}
	return dir, true
}

// List returns the installed recipes by name.
func (lib Library) List() ([]Installed, error) {
	entries, err := os.ReadDir(lib.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Installed
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, ok := lib.Dir(e.Name()); ok {
			out = append(out, *lib.load(e.Name()))
		}
	}
	slices.SortFunc(out, func(a, b Installed) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Remove deletes an installed recipe.
func (lib Library) Remove(name string) error {
	dir, ok := lib.Dir(name)
	if !ok {
		return fmt.Errorf("no installed recipe %q in %s", name, lib.Root)
	}
	return os.RemoveAll(dir)
}

func (lib Library) load(name string) *Installed {
	dir := filepath.Join(lib.Root, name)
	in := &Installed{Name: name, Dir: dir}
	in.Recipe, in.Err = Load(dir)
	if raw, err := os.ReadFile(filepath.Join(dir, installRecord)); err == nil {
		var info installInfo
		if json.Unmarshal(raw, &info) == nil {
			in.InstalledAt, _ = time.Parse(time.RFC3339, info.InstalledAt)
			in.Source = info.Source
		}
	}
	if in.InstalledAt.IsZero() {
		if st, err := os.Stat(dir); err == nil {
			in.InstalledAt = st.ModTime().UTC()
		}
	}
	return in
}

// libraryName refuses a recipe name that cannot be a library directory:
// recipe names may be "." or ".." or start with a dot.
func libraryName(name string) error {
	if !nodeName.MatchString(name) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("recipe name %q cannot be installed; it must not start with a dot", name)
	}
	return nil
}
