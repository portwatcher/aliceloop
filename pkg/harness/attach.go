package harness

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // attached reference images
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Attachment kinds: what a file given to a cook is, decided by Attach from
// the file itself.
const (
	// AttachRecipe is the base recipe the cook derives from (one at most):
	// a directory with recipe.json, a recipe .zip or an installed name.
	AttachRecipe = "recipe"
	// AttachText (.txt, .md, .markdown, .text) is appended to the task.
	AttachText = "text"
	// AttachImage (PNG, JPEG, GIF) is stored as a reference image the
	// model sees in its first request; it is not a live frame. A copy goes
	// to attachments/ in the recipe directory, so a supplied map can be
	// registered as a world_map attachment.
	AttachImage = "image"
	// AttachExecutable (.exe) is the game's executable; it answers
	// ask_exe_dir.
	AttachExecutable = "executable"
	// AttachFile is anything else (a route, a JSON or YAML file, a BetterGI
	// export): copied into the recipe directory under attachments/, for the
	// model to read in its task and register with put_attachment.
	AttachFile = "file"
	// AttachRun is a recipe run's evidence directory (run.json of
	// `aliceloop run`, ~/.aliceloop/runs/<recipe>/<id>) or a bare run id:
	// what the run observed, for revising the recipe (revise.go). Nothing
	// is copied; its judged frames are live frames of the game.
	AttachRun = "run"
)

// AttachKinds are the kinds a cook accepts.
var AttachKinds = []string{AttachRecipe, AttachRun, AttachText, AttachImage, AttachExecutable, AttachFile}

// Limits of attached files.
const (
	maxAttachText  = 256 << 10 // a text appended to the task
	maxAttachFile  = 64 << 20  // a file copied into the recipe
	maxInlineFile  = 16 << 10  // a file whose text the task shows
	attachmentsDir = "attachments"
)

// Attachment is one file or recipe given to a cook (Options.Attachments):
// pasted or dragged into the terminal flow, --attach, or uploaded in the
// console. Stored says where the cook put it: a file's copy in the recipe
// directory, an image's id in the session. File is an image's copy in the
// recipe directory.
type Attachment struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size,omitempty"`
	Stored string `json:"stored,omitempty"`
	File   string `json:"file,omitempty"`
}

// Attach types path with the recipes installed in lib (Attacher).
func Attach(path string, lib recipe.Library) (Attachment, error) {
	return Attacher{Library: lib}.Attach(path)
}

// Attacher types the files given to a cook. RunsRoot is where recipe runs
// keep their evidence (~/.aliceloop/runs); without it a bare run id is
// not looked up.
type Attacher struct {
	Library  recipe.Library
	RunsRoot string
}

// Attach types path: a directory with recipe.json, a recipe .zip or (when
// no such file exists) the name of a recipe installed in the library is a
// recipe; a directory with a run's run.json, or a bare run id found under
// RunsRoot, is a run; other files are typed by extension and content.
// Digest is the SHA-256 of the file, of recipe.json for a recipe and of
// run.json for a run.
func (at Attacher) Attach(path string) (Attachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		if dir, ok := at.Library.Dir(path); ok {
			return recipeAttachment(path, dir)
		}
		if at.RunsRoot != "" && runID.MatchString(path) {
			dir, err := FindRun(at.RunsRoot, path)
			if err == nil {
				return runAttachment(path, dir)
			}
			if !errors.Is(err, os.ErrNotExist) {
				return Attachment{}, fmt.Errorf("attach %s: %w", path, err)
			}
			return Attachment{}, fmt.Errorf("attach %s: no such file, directory, installed recipe or run", path)
		}
		return Attachment{}, fmt.Errorf("attach %s: no such file, directory or installed recipe", path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Attachment{}, err
	}
	if info.IsDir() {
		if _, err := os.Stat(filepath.Join(abs, recipe.ManifestFile)); err == nil {
			return recipeAttachment(abs, abs)
		}
		if _, err := os.Stat(filepath.Join(abs, runFile)); err == nil {
			return runAttachment(path, abs)
		}
		return Attachment{}, fmt.Errorf("attach %s: a directory is attached only as a recipe (it holds %s) or a run's evidence (it holds %s)", path, recipe.ManifestFile, runFile)
	}
	if !info.Mode().IsRegular() {
		return Attachment{}, fmt.Errorf("attach %s: not a regular file", path)
	}
	ext := strings.ToLower(filepath.Ext(abs))
	if ext == ".zip" {
		dir, cleanup, err := recipe.Resolve(abs, at.Library)
		if err != nil {
			return Attachment{}, fmt.Errorf("attach %s: a .zip is attached only as a packed recipe: %w", path, err)
		}
		defer cleanup()
		a, err := recipeAttachment(abs, dir)
		return a, err
	}
	a := Attachment{Path: abs, Name: filepath.Base(abs), Size: info.Size()}
	if ext == ".exe" {
		a.Kind = AttachExecutable
		return a, nil
	}
	if info.Size() > maxAttachFile {
		return Attachment{}, fmt.Errorf("attach %s: %d bytes is more than %d", path, info.Size(), maxAttachFile)
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return Attachment{}, err
	}
	a.Digest = recipe.Hash(data)
	switch {
	case ext == ".txt" || ext == ".md" || ext == ".markdown" || ext == ".text":
		if len(data) > maxAttachText || !utf8.Valid(data) {
			return Attachment{}, fmt.Errorf("attach %s: a task text must be UTF-8 and at most %d bytes", path, maxAttachText)
		}
		a.Kind = AttachText
	case isImage(data):
		a.Kind = AttachImage
	default:
		a.Kind = AttachFile
	}
	return a, nil
}

func isImage(data []byte) bool {
	_, _, err := image.DecodeConfig(bytes.NewReader(data))
	return err == nil
}

func recipeAttachment(given, dir string) (Attachment, error) {
	l, err := recipe.Load(dir)
	if err != nil {
		return Attachment{}, fmt.Errorf("attach %s: %w", given, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, recipe.ManifestFile))
	if err != nil {
		return Attachment{}, err
	}
	return Attachment{Path: given, Kind: AttachRecipe, Name: l.Name, Digest: recipe.Hash(raw)}, nil
}

// checkAttachments refuses a list the cook cannot use.
func checkAttachments(list []Attachment) error {
	recipes, exes := 0, 0
	for _, a := range list {
		switch {
		case !slices.Contains(AttachKinds, a.Kind):
			return fmt.Errorf("attachment %s has unknown kind %q", a.Path, a.Kind)
		case a.Kind == AttachRecipe:
			recipes++
		case a.Kind == AttachExecutable:
			exes++
		}
	}
	if recipes > 1 {
		return fmt.Errorf("%d recipes attached: a cook derives from one base recipe at most", recipes)
	}
	if exes > 1 {
		return fmt.Errorf("%d executables attached: a recipe drives one game", exes)
	}
	return nil
}

// placeFiles copies the attached files and images into the recipe
// directory before the session starts and returns the task with the
// attached texts. An image's copy is only a file the model may register
// (a world_map); the image itself is stored in the session by storeImages.
func placeFiles(list []Attachment, recipeDir, task string) (string, error) {
	for i := range list {
		a := &list[i]
		switch a.Kind {
		case AttachText:
			data, err := os.ReadFile(a.Path)
			if err != nil {
				return "", err
			}
			task = strings.TrimSpace(task + "\n\n# Attached " + a.Name + "\n" + string(data))
			a.Stored = "task"
		case AttachFile:
			rel, err := copyIntoRecipe(a.Path, recipeDir)
			if err != nil {
				return "", err
			}
			a.Stored = rel
		case AttachImage:
			rel, err := copyIntoRecipe(a.Path, recipeDir)
			if err != nil {
				return "", err
			}
			a.File = rel
		}
	}
	return task, nil
}

// copyIntoRecipe copies a file to attachments/<name> in the recipe
// directory, numbering the name when it is taken.
func copyIntoRecipe(src, recipeDir string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	base := filepath.Base(src)
	ext := filepath.Ext(base)
	if err := os.MkdirAll(filepath.Join(recipeDir, attachmentsDir), 0o755); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(base, ext), n, ext)
		}
		dst := filepath.Join(recipeDir, attachmentsDir, name)
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if os.IsExist(err) {
			if old, rerr := os.ReadFile(dst); rerr == nil && bytes.Equal(old, data) {
				return attachmentsDir + "/" + name, nil
			}
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return attachmentsDir + "/" + name, err
	}
}

// storeImages stores the attached images in the session as reference
// images of source "attach:<name>": not live, so they measure and confirm
// nothing.
func (b *Build) storeImages() error {
	for i := range b.S.Attachments {
		a := &b.S.Attachments[i]
		if a.Kind != AttachImage || a.Stored != "" {
			continue
		}
		f, err := os.Open(a.Path)
		if err != nil {
			return err
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			return fmt.Errorf("attached image %s: %w", a.Path, err)
		}
		info, err := b.images.add(img, "attach:"+a.Name, false)
		if err != nil {
			return err
		}
		a.Stored = info.ID
	}
	return nil
}

// attachedExecutable is the executable attached to the cook, if any.
func (b *Build) attachedExecutable() string {
	for _, a := range b.S.Attachments {
		if a.Kind == AttachExecutable && isFile(a.Path) {
			return a.Path
		}
	}
	return ""
}

// attachmentsText is what the task message says about the attachments.
func (b *Build) attachmentsText() string {
	var s strings.Builder
	for _, a := range b.S.Attachments {
		switch a.Kind {
		case AttachImage:
			fmt.Fprintf(&s, "\nAttached reference image %s (%s): shown below; not a live frame, so it measures and confirms nothing. Use it to recognise screens, never as a source of coordinates.", a.Stored, a.Name)
			if a.File != "" {
				fmt.Fprintf(&s, " It is also copied to %s in the recipe directory (sha256 %s): when it is a map of the game world, register that file with put_attachment as kind world_map for a minimap localizer; it never becomes a template (templates come from crop_template).", a.File, a.Digest)
			}
		case AttachExecutable:
			fmt.Fprintf(&s, "\nAttached game executable: %s (ask_exe_dir returns it).", a.Path)
		case AttachFile:
			fmt.Fprintf(&s, "\nAttached file %s, copied to %s in the recipe directory (sha256 %s). Register it with put_attachment when the recipe uses it (a route, a map frame, key bindings).", a.Name, a.Stored, a.Digest)
			if data, err := os.ReadFile(filepath.Join(b.S.RecipeDir, filepath.FromSlash(a.Stored))); err == nil && len(data) <= maxInlineFile && utf8.Valid(data) {
				fmt.Fprintf(&s, " Its text:\n~~~\n%s\n~~~", strings.TrimRight(string(data), "\n"))
			} else {
				s.WriteString(" It is too large or not text to show here.")
			}
		case AttachRun:
			s.WriteString(b.importedText(a))
		}
	}
	return s.String()
}

// attachedImages lists the reference images for the status message.
func (b *Build) attachedImages() []string {
	var out []string
	for _, i := range b.S.Images {
		if name, ok := strings.CutPrefix(i.Source, "attach:"); ok {
			out = append(out, fmt.Sprintf("%s %dx%d (%s)", i.ID, i.Width, i.Height, name))
		}
	}
	return out
}
