package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Base is the recipe a derived cook started from (an Attachment of kind
// recipe), recorded in session.json and cook.json.
type Base struct {
	Name string `json:"name"`
	// Source is the attachment's path: a directory, an installed name or
	// a .zip.
	Source string `json:"source"`
	// Dir is the directory the files were copied from (a temporary one
	// for a .zip, gone after the copy).
	Dir string `json:"dir"`
	// Digest is recipe.Hash of the base's recipe.json.
	Digest  string   `json:"digest"`
	Entries []string `json:"entries"`
	Screens int      `json:"screens"`
	Nodes   int      `json:"nodes"`
}

// RecordFile is the cook's record next to recipe.json; LegacyRecordFile is
// the name builds before the rename wrote.
const (
	RecordFile       = "cook.json"
	LegacyRecordFile = "build.json"
)

// Recipe directory states (CheckRecipeDir).
const (
	DirNew      = "new"      // missing or empty: the cook writes a new recipe there
	DirContinue = "continue" // holds recipe.json: the cook continues or extends it
)

// CheckRecipeDir says what a cook does with dir: write a new recipe into a
// missing or empty directory, or continue the recipe.json it holds. A
// directory with other files and no recipe.json is refused, and so is
// deriving (derive: a recipe is attached) into a directory that already
// holds a recipe. A directory holding only a cook record and attached
// files (a cook that stopped before its first patch) counts as empty.
func CheckRecipeDir(dir string, derive bool) (string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return DirNew, nil
	}
	if err != nil {
		return "", err
	}
	var other []string
	for _, e := range entries {
		switch e.Name() {
		case recipe.ManifestFile:
			if derive {
				return "", fmt.Errorf("%s already holds a recipe; an attached base recipe is derived into a new or empty directory (aliceloop cook NEW_DIR)", dir)
			}
			return DirContinue, nil
		case RecordFile, LegacyRecordFile, attachmentsDir:
		default:
			other = append(other, e.Name())
		}
	}
	if len(other) > 0 {
		return "", fmt.Errorf("%s is not empty and holds no %s (it has %s): cook into a new or empty directory (aliceloop cook NEW_DIR), or into a recipe directory to continue it",
			dir, recipe.ManifestFile, shorten(strings.Join(other, ", "), 80))
	}
	return DirNew, nil
}

// RecipeName is the name a cook gives the recipe in dir: the directory's
// base name with characters a recipe name cannot hold replaced by _.
func RecipeName(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	name := safeRecipeName.ReplaceAllString(filepath.Base(abs), "_")
	if len(name) > 96 {
		name = name[:96]
	}
	return name, nil
}

// ResumeDir is the session --resume continues for the recipe in dir: the
// named one or the newest, looked up under each root in order (the cooks
// root, then the builds root of earlier versions).
func ResumeDir(roots []string, dir, session string) (string, error) {
	name, err := RecipeName(dir)
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		if session != "" {
			p := filepath.Join(root, name, session)
			if _, err := os.Stat(filepath.Join(p, sessionFile)); err == nil {
				return p, nil
			}
			continue
		}
		if p, err := LatestSession(root, name); err == nil {
			return p, nil
		}
	}
	if session != "" {
		return "", fmt.Errorf("no cook session %s for %s under %s", session, name, strings.Join(roots, " or "))
	}
	return "", fmt.Errorf("no cook session to resume for %s under %s", name, strings.Join(roots, " or "))
}

// derive copies the base recipe into the recipe directory under the
// cook's name.
func derive(source string, lib recipe.Library, dir, name string) (*Base, error) {
	src, cleanup, err := recipe.Resolve(source, lib)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	base, err := recipe.Load(src)
	if err != nil {
		return nil, fmt.Errorf("base recipe %s: %w", source, err)
	}
	raw, err := os.ReadFile(filepath.Join(src, recipe.ManifestFile))
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	if _, err := base.CopyTo(dir, name); err != nil {
		return nil, fmt.Errorf("copy the base recipe %s: %w", source, err)
	}
	b := &Base{Name: base.Name, Source: source, Dir: abs, Digest: recipe.Hash(raw), Screens: len(base.Screens), Nodes: len(base.Nodes), Entries: []string{}}
	for _, e := range base.Entries {
		b.Entries = append(b.Entries, e.Name)
	}
	return b, nil
}

// deriveGuide is appended to the guide when the cook derives a recipe.
const deriveGuide = `

# Deriving from a base recipe
This cook started from a copy of an existing recipe (the status message names it). Its game block, entries, screens, nodes, avoid list and attachments are already in recipe.json under the new name; the task says what to change ("everything the same, change the route", "change the team and the rotation"). Change only what the task asks, plus what that change forces. game.id and the manifest may change when the task says so.
Nothing of the base's verification carried over: the done criteria hold for the derived recipe on its own. Re-confirm untouched screens and nodes with test_node on live frames and run_entry from the start screen instead of re-measuring them; their frame-space values were measured for the base and recipe_patch accepts them unchanged. Measure on a live frame only what you add or change.`

// derivedStatus is the status line of a derived cook.
func (b *Build) derivedStatus() string {
	f := b.S.From
	if f == nil {
		return ""
	}
	digest := f.Digest
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return fmt.Sprintf("Derived from recipe %s (recipe.json sha256 %s…, from %s; entries %s; %d screens, %d nodes). Its confirmations and passes did not carry over: re-confirm what the task leaves unchanged with test_node and run_entry, measure only what changes.\n",
		f.Name, digest, f.Source, strings.Join(f.Entries, ", "), f.Screens, f.Nodes)
}
