package planner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// ManifestFile names the attachment manifest inside an --attach directory.
const ManifestFile = "manifest.json"

// AttachmentKinds lists the per-game data a manifest may describe.
var AttachmentKinds = []string{"template", "route", "map", "screen_catalog", "roi_set", "key_bindings", "other"}

const (
	maxAttachments     = 256
	maxManifestBytes   = 1 << 20
	maxAttachmentField = 300
)

// Attachment is one per-game data file or directory. The model sees these
// fields only, never the contents.
type Attachment struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Coverage    string `json:"coverage"`
}

// Attachments is a validated manifest. Dir locates the files on disk; Ref is
// the prefix a compiled result uses to reference them, relative to where the
// result is saved, or Dir itself when no location is known.
type Attachments struct {
	Dir   string
	Ref   string
	Items []Attachment
}

var attachmentName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// LoadAttachments reads and validates DIR/manifest.json: unique names, known
// kinds, one-line descriptions and coverage, and relative paths that stay
// inside DIR and exist.
func LoadAttachments(dir string) (*Attachments, error) {
	f, err := os.Open(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, fmt.Errorf("attachments: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
	if err != nil {
		return nil, fmt.Errorf("attachments: %w", err)
	}
	if len(data) > maxManifestBytes {
		return nil, fmt.Errorf("attachments: %s exceeds %d bytes", ManifestFile, maxManifestBytes)
	}
	var manifest struct {
		Attachments []Attachment `json:"attachments"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("attachments: %s: %w", ManifestFile, err)
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, fmt.Errorf("attachments: %s must contain one JSON object", ManifestFile)
	}
	a := &Attachments{Dir: dir, Ref: filepath.ToSlash(filepath.Clean(dir)), Items: manifest.Attachments}
	if err = a.Validate(); err != nil {
		return nil, err
	}
	return a, nil
}

// Validate checks the manifest entries and that every path exists in Dir.
func (a *Attachments) Validate() error {
	if len(a.Items) == 0 || len(a.Items) > maxAttachments {
		return fmt.Errorf("attachments: the manifest needs 1–%d attachments", maxAttachments)
	}
	names := map[string]bool{}
	for i, item := range a.Items {
		where := fmt.Sprintf("attachments[%d]", i)
		if !attachmentName.MatchString(item.Name) || names[item.Name] {
			return fmt.Errorf("%s: name %q must be unique, 1–64 letters, digits, '_', '-' or '.'", where, item.Name)
		}
		names[item.Name] = true
		if !knownKind(item.Kind) {
			return fmt.Errorf("%s (%s): kind %q must be one of %s", where, item.Name, item.Kind, strings.Join(AttachmentKinds, ", "))
		}
		for field, value := range map[string]string{"description": item.Description, "coverage": item.Coverage} {
			if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n") || utf8.RuneCountInString(value) > maxAttachmentField {
				return fmt.Errorf("%s (%s): %s needs one line of 1–%d characters", where, item.Name, field, maxAttachmentField)
			}
		}
		clean, err := attachmentPath(item.Path)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", where, item.Name, err)
		}
		if _, err = os.Stat(filepath.Join(a.Dir, filepath.FromSlash(clean))); err != nil {
			return fmt.Errorf("%s (%s): path %s does not exist in %s", where, item.Name, item.Path, a.Dir)
		}
		a.Items[i].Path = clean
	}
	return nil
}

func knownKind(kind string) bool {
	for _, k := range AttachmentKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// attachmentPath normalizes a manifest path; it must be relative and stay
// inside the attachment directory.
func attachmentPath(p string) (string, error) {
	slashed := strings.ReplaceAll(p, `\`, "/")
	clean := path.Clean(slashed)
	if p == "" || path.IsAbs(slashed) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path %q must be relative and inside the attachment directory", p)
	}
	return clean, nil
}

// ref is the path a result uses for an attachment file.
func (a *Attachments) ref(p string) string {
	return a.prefix() + p
}

// prefix is never empty, so references stay recognizable in the result.
func (a *Attachments) prefix() string {
	if a.Ref == "" {
		return "./"
	}
	return strings.TrimSuffix(a.Ref, "/") + "/"
}

// Manifest renders the attachment list for the model: metadata only.
func (a *Attachments) Manifest() string {
	var b strings.Builder
	b.WriteString("Attachment manifest (reference data; you see this metadata only, never file contents). Reference an attachment file by its ref exactly, for example as a template ROI path; a directory ref may be followed by /FILE only when its description or coverage names FILE. Do not invent files absent from this list or the request; record what is missing as an assumption.\n")
	for _, item := range a.Items {
		fmt.Fprintf(&b, "- %s (%s) ref: %s: %s Coverage: %s\n", item.Name, item.Kind, a.ref(item.Path), item.Description, item.Coverage)
	}
	return b.String()
}

// CheckReferences finds every string in a compiled result that points into
// the attachment directory and verifies that it names an attachment, or a
// file inside a directory attachment, that exists.
func (a *Attachments) CheckReferences(canonical []byte) error {
	var value any
	if err := json.Unmarshal(canonical, &value); err != nil {
		return err
	}
	prefix := a.prefix()
	var refs []string
	collectStrings(value, func(s string) {
		if strings.HasPrefix(filepath.ToSlash(s), prefix) {
			refs = append(refs, filepath.ToSlash(s))
		}
	})
	sort.Strings(refs)
	for _, ref := range refs {
		rel, err := attachmentPath(strings.TrimPrefix(ref, prefix))
		if err != nil {
			return fmt.Errorf("attachment reference %s: %w", ref, err)
		}
		if !a.covers(rel) {
			return fmt.Errorf("attachment reference %s is not in the manifest", ref)
		}
		if _, err = os.Stat(filepath.Join(a.Dir, filepath.FromSlash(rel))); err != nil {
			return fmt.Errorf("attachment reference %s does not exist", ref)
		}
	}
	return nil
}

func (a *Attachments) covers(rel string) bool {
	for _, item := range a.Items {
		if rel == item.Path || strings.HasPrefix(rel, item.Path+"/") {
			return true
		}
	}
	return false
}

func collectStrings(v any, visit func(string)) {
	switch value := v.(type) {
	case string:
		visit(value)
	case map[string]any:
		for _, child := range value {
			collectStrings(child, visit)
		}
	case []any:
		for _, child := range value {
			collectStrings(child, visit)
		}
	}
}
