package recipe

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// A packed recipe is a zip of exactly what a run loads: recipe.json, the
// generated pipeline, every file under image/ and every attachment, at the
// archive's root. Generators, evidence and anything else stay out.

// Limits of an archive Unpack accepts.
const (
	maxPackFiles     = 10000
	maxPackFileBytes = 256 << 20
	maxPackBytes     = 1 << 30
)

// Pack checks the recipe at dir with Load and writes it to w as a zip.
func Pack(dir string, w io.Writer) (*Loaded, error) {
	l, err := Load(dir)
	if err != nil {
		return nil, err
	}
	files, err := Files(l)
	if err != nil {
		return nil, err
	}
	zw := zip.NewWriter(w)
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(data); err != nil {
			return nil, err
		}
	}
	return l, zw.Close()
}

// Files lists the recipe's own files as slash paths, sorted: recipe.json,
// the generated pipeline, everything under image/ and every attachment.
// Pack zips them and a derived cook copies them.
func Files(l *Loaded) ([]string, error) {
	files := []string{ManifestFile, "pipeline/" + l.Name + ".json"}
	err := filepath.WalkDir(filepath.Join(l.Dir, "image"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(l.Dir, p)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, a := range l.Attachments {
		files = append(files, a.Path)
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// allowedFile reports whether an archive member belongs to the recipe r.
func (r Recipe) allowedFile(name string) bool {
	if name == ManifestFile || name == "pipeline/"+r.Name+".json" || strings.HasPrefix(name, "image/") {
		return true
	}
	return slices.ContainsFunc(r.Attachments, func(a Attachment) bool { return a.Path == name })
}

// Unpack extracts a packed recipe into dir, which must not exist, and loads
// it. It refuses absolute paths, drive letters, backslashes and ".."
// components, links and other special files, members outside the recipe's
// own files, and archives over its size limits. One top-level directory
// around the recipe (a zipped folder) is stripped.
func Unpack(archive, dir string) (*Loaded, error) {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	members, prefix, err := archiveMembers(zr.File)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	manifest, ok := members[ManifestFile]
	if !ok {
		return nil, fmt.Errorf("%s: no %s at its root", archive, ManifestFile)
	}
	raw, err := readMember(manifest)
	if err != nil {
		return nil, err
	}
	var r Recipe
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s: %s: %w", archive, ManifestFile, err)
	}
	for name := range members {
		if !r.allowedFile(name) {
			return nil, fmt.Errorf("%s: %s%s is not part of the recipe", archive, prefix, name)
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return nil, err
	}
	for name, f := range members {
		data, err := readMember(f)
		if err != nil {
			return nil, err
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return nil, err
		}
	}
	return Load(dir)
}

// archiveMembers maps each file's clean slash path, the wrapping directory
// removed, to its entry.
func archiveMembers(files []*zip.File) (map[string]*zip.File, string, error) {
	if len(files) > maxPackFiles {
		return nil, "", fmt.Errorf("more than %d members", maxPackFiles)
	}
	var total uint64
	out := map[string]*zip.File{}
	for _, f := range files {
		name := f.Name
		if err := safeMember(name); err != nil {
			return nil, "", err
		}
		if f.Mode().IsDir() {
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, "", fmt.Errorf("%s is not a regular file", name)
		}
		if f.UncompressedSize64 > maxPackFileBytes {
			return nil, "", fmt.Errorf("%s is larger than %d bytes", name, maxPackFileBytes)
		}
		if total += f.UncompressedSize64; total > maxPackBytes {
			return nil, "", fmt.Errorf("larger than %d bytes", maxPackBytes)
		}
		if out[name] != nil {
			return nil, "", fmt.Errorf("%s appears twice", name)
		}
		out[name] = f
	}
	if _, ok := out[ManifestFile]; ok || len(out) == 0 {
		return out, "", nil
	}
	prefix := ""
	for name := range out {
		top, _, _ := strings.Cut(name, "/")
		if prefix != "" && prefix != top+"/" {
			return out, "", nil
		}
		prefix = top + "/"
	}
	stripped := make(map[string]*zip.File, len(out))
	for name, f := range out {
		rest := strings.TrimPrefix(name, prefix)
		if rest == name || rest == "" {
			return out, "", nil
		}
		stripped[rest] = f
	}
	return stripped, prefix, nil
}

// safeMember refuses a member name that could leave the target directory.
func safeMember(name string) error {
	clean := strings.TrimSuffix(name, "/")
	switch {
	case clean == "", strings.ContainsAny(name, `\:`), strings.HasPrefix(name, "/"), path.Clean(clean) != clean,
		clean == "..", strings.HasPrefix(clean, "../"):
		return fmt.Errorf("unsafe member name %q", name)
	}
	return nil
}

// readMember reads a member, refusing one that is longer than its header
// says.
func readMember(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(f.UncompressedSize64)+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Name, err)
	}
	if uint64(len(data)) != f.UncompressedSize64 {
		return nil, fmt.Errorf("%s: size differs from its header", f.Name)
	}
	return data, nil
}
