package maaext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/classifier"
)

func LibraryName() string {
	switch runtime.GOOS {
	case "windows":
		return "MaaFramework.dll"
	case "darwin":
		return "libMaaFramework.dylib"
	default:
		return "libMaaFramework.so"
	}
}
func FindLibrary(root, override string) (string, error) {
	if override != "" {
		p, e := filepath.Abs(override)
		if e != nil {
			return "", e
		}
		info, e := os.Stat(p)
		if e != nil {
			return "", e
		}
		if info.IsDir() {
			root = p
		} else {
			return p, nil
		}
	}
	if override == "" {
		if m, e := readManifest(root); e == nil {
			root = filepath.Join(root, m.Directory)
		}
	}
	var found string
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() && d.Name() == LibraryName() {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	if found == "" {
		return "", fmt.Errorf("%s not installed; run aliceloop runtime install", LibraryName())
	}
	return filepath.Abs(found)
}

// manifestFile, under the runtime directory, selects the installed
// version. It is replaced in one rename, last of all, so an installation
// that fails leaves the previous one (or none) selected.
const manifestFile = "current.json"

type runtimeManifest struct {
	Directory string `json:"directory"`
	SHA256    string `json:"sha256"`
	// Files are the installed files' sizes by slash path relative to
	// Directory; manifests written before 2026-10-30 have none.
	Files map[string]int64 `json:"files,omitempty"`
}

func readManifest(root string) (runtimeManifest, error) {
	var m runtimeManifest
	b, err := os.ReadFile(filepath.Join(root, manifestFile))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s: %w", manifestFile, err)
	}
	if !safeName(m.Directory) {
		return m, fmt.Errorf("%s names no installed directory", manifestFile)
	}
	return m, nil
}

func safeName(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s && !strings.ContainsAny(s, `/\:`)
}

// Installed is the runtime the manifest selects.
type Installed struct {
	Version string // the release tag, its directory's name
	Library string // the native library's path
}

// VerifyRuntime checks the runtime under root without loading it: the
// manifest selects a directory, every file the installation recorded is
// there at its size, and the library is among them. It reads no file's
// content, so it is fast enough for every start of the console.
func VerifyRuntime(root string) (Installed, error) {
	m, err := readManifest(root)
	if err != nil {
		return Installed{}, err
	}
	dir := filepath.Join(root, m.Directory)
	for rel, size := range m.Files {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return Installed{}, fmt.Errorf("%s is missing from %s", rel, m.Directory)
		}
		if info.Size() != size {
			return Installed{}, fmt.Errorf("%s in %s has %d bytes, not %d", rel, m.Directory, info.Size(), size)
		}
	}
	lib, err := FindLibrary(dir, "")
	if err != nil {
		return Installed{}, err
	}
	return Installed{Version: m.Directory, Library: lib}, nil
}

func FindResource(root, override string) string {
	if override != "" {
		return override
	}
	if root == "" {
		return ""
	}
	res := filepath.Join(root, "resource")
	for _, name := range ocrModels {
		if info, e := os.Stat(filepath.Join(res, "model", "ocr", name)); e != nil || info.IsDir() || info.Size() == 0 {
			return ""
		}
	}
	return res
}

// Installer installs the official MaaFramework release for this platform,
// the OCR models and the classifier models. All are idempotent: what
// VerifyRuntime, VerifyOCR and VerifyClassifiers accept is kept without a
// request; what they reject is downloaded again, resumed where an earlier
// try stopped.
type Installer struct {
	// Client defaults to an *http.Client; tests pass a fake release source.
	Client     Fetcher
	ReleaseURL string
	OCRBaseURL string
	IncludeOCR bool
	// IncludeModels installs the classifier models too; Classifiers
	// replaces classifier.Models (tests).
	IncludeModels bool
	Classifiers   []classifier.Model
	// Progress, when set, follows the installation.
	Progress Progress
}

func (i Installer) client() Fetcher {
	if i.Client == nil {
		return &http.Client{Timeout: 30 * time.Minute}
	}
	return i.Client
}

// Install installs the runtime under root (and the OCR models with
// IncludeOCR, the classifier models with IncludeModels) and returns the
// library's path.
func (i Installer) Install(ctx context.Context, root string) (string, error) {
	inst, err := VerifyRuntime(root)
	if err != nil {
		if inst, err = i.installRuntime(ctx, root, err); err != nil {
			return "", err
		}
	}
	if i.IncludeOCR {
		if _, err := i.InstallOCR(ctx, root); err != nil {
			return "", err
		}
	}
	if i.IncludeModels {
		if _, err := i.InstallClassifiers(ctx, root); err != nil {
			return "", err
		}
	}
	return inst.Library, nil
}

type releaseAsset struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	URL    string `json:"browser_download_url"`
}

// latestAsset asks the release API for the newest release's archive for
// this platform.
func (i Installer) latestAsset(ctx context.Context) (string, releaseAsset, error) {
	url := i.ReleaseURL
	if url == "" {
		url = "https://api.github.com/repos/MaaXYZ/MaaFramework/releases/latest"
	}
	var release struct {
		TagName string         `json:"tag_name"`
		Assets  []releaseAsset `json:"assets"`
	}
	var last error
	for attempt := 1; attempt <= downloadAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return "", releaseAsset{}, ctx.Err()
			case <-time.After(retryDelay(attempt - 1)):
			}
		}
		if last = i.getJSON(ctx, url, &release); last == nil {
			break
		}
		var perm errPermanent
		if ctx.Err() != nil || errors.As(last, &perm) {
			break
		}
	}
	if last != nil {
		return "", releaseAsset{}, fmt.Errorf("MaaFramework release: %w", last)
	}
	if !safeName(release.TagName) {
		return "", releaseAsset{}, fmt.Errorf("invalid release tag")
	}
	osname := map[string]string{"darwin": "macos", "windows": "win", "linux": "linux"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if osname == "" || arch == "" {
		return "", releaseAsset{}, fmt.Errorf("unsupported runtime platform")
	}
	prefix := "MAA-" + osname + "-" + arch + "-"
	for _, a := range release.Assets {
		if strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, ".zip") && safeName(a.Name) {
			return release.TagName, a, nil
		}
	}
	return "", releaseAsset{}, fmt.Errorf("release %s has no %s zip", release.TagName, prefix)
}

func (i Installer) getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errPermanent{err}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := i.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("release API returned HTTP %d", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode != http.StatusForbidden {
			return errPermanent{err}
		}
		return err
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

// maxArchive bounds the runtime archive.
const maxArchive = 2 << 30

// installRuntime downloads, checks, unpacks and selects the newest
// release; why is what VerifyRuntime found wrong.
func (i Installer) installRuntime(ctx context.Context, root string, why error) (Installed, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return Installed{}, err
	}
	if !errors.Is(why, os.ErrNotExist) {
		i.Progress.report("release", "repairing the runtime: "+why.Error(), 0, 0)
	}
	// Stages a crashed installation left behind.
	if old, _ := filepath.Glob(filepath.Join(root, ".install-*")); len(old) > 0 {
		for _, d := range old {
			os.RemoveAll(d)
		}
	}
	i.Progress.report("release", "asking for the latest MaaFramework release", 0, 0)
	tag, asset, err := i.latestAsset(ctx)
	if err != nil {
		return Installed{}, err
	}
	// The archive is kept between tries in .downloads, so a failed or
	// cancelled installation resumes it.
	archive := filepath.Join(root, ".downloads", asset.Name)
	sum, err := i.fetchArchive(ctx, asset, archive)
	if err != nil {
		return Installed{}, err
	}
	stage, err := os.MkdirTemp(root, ".install-*")
	if err != nil {
		return Installed{}, err
	}
	defer os.RemoveAll(stage)
	dest := filepath.Join(stage, "unpacked")
	i.Progress.report("extract", "unpacking "+asset.Name, 0, 0)
	if err = extractZip(ctx, archive, dest); err != nil {
		// A part that resumed into something other than the archive.
		os.Remove(archive)
		return Installed{}, fmt.Errorf("unpacking %s: %w", asset.Name, err)
	}
	if _, err = FindLibrary(dest, ""); err != nil {
		return Installed{}, err
	}
	files, err := fileSizes(dest)
	if err != nil {
		return Installed{}, err
	}
	final := filepath.Join(root, tag)
	if _, err = os.Stat(final); err == nil {
		// A broken copy of this version: set it aside, then drop it.
		if err = os.Rename(final, filepath.Join(stage, "previous")); err != nil {
			return Installed{}, fmt.Errorf("replacing the broken %s (is AliceLoop running a recipe?): %w", final, err)
		}
	}
	if err = os.Rename(dest, final); err != nil {
		return Installed{}, err
	}
	manifest, _ := json.Marshal(runtimeManifest{Directory: tag, SHA256: sum, Files: files})
	if err = atomicWrite(filepath.Join(root, manifestFile), manifest); err != nil {
		return Installed{}, err
	}
	os.Remove(archive)
	os.Remove(filepath.Dir(archive)) // only when empty
	return VerifyRuntime(root)
}

// fetchArchive downloads asset to path and checks its digest; a file that
// fails the check is fetched once more from the start. It returns the
// archive's SHA-256.
func (i Installer) fetchArchive(ctx context.Context, asset releaseAsset, path string) (string, error) {
	for try := 1; ; try++ {
		if _, err := os.Stat(path); err != nil {
			if err = download(ctx, i.client(), asset.URL, path, maxArchive, asset.Name, i.Progress); err != nil {
				return "", err
			}
		}
		i.Progress.report("verify", "checking "+asset.Name, 0, 0)
		sum, err := FileSHA256(path)
		if err != nil {
			return "", err
		}
		if asset.Digest == "" || asset.Digest == "sha256:"+sum {
			return sum, nil
		}
		os.Remove(path)
		if try == 2 {
			return "", fmt.Errorf("release checksum mismatch for %s", asset.Name)
		}
	}
}

// FileSHA256 is the hex SHA-256 of the file at path.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
