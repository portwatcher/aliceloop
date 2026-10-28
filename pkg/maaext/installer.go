package maaext

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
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
		if b, e := os.ReadFile(filepath.Join(root, "current.json")); e == nil {
			var m struct {
				Directory string `json:"directory"`
			}
			if json.Unmarshal(b, &m) == nil && filepath.Base(m.Directory) == m.Directory && m.Directory != "" {
				root = filepath.Join(root, m.Directory)
			}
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

func FindResource(root, override string) string {
	if override != "" {
		return override
	}
	if root == "" {
		return ""
	}
	res := filepath.Join(root, "resource")
	for _, name := range []string{"det.onnx", "rec.onnx", "keys.txt"} {
		if info, e := os.Stat(filepath.Join(res, "model", "ocr", name)); e != nil || info.IsDir() || info.Size() == 0 {
			return ""
		}
	}
	return res
}

type Installer struct {
	Client     *http.Client
	ReleaseURL string
	OCRBaseURL string
	IncludeOCR bool
}

func (i Installer) Install(ctx context.Context, root string) (string, error) {
	client := i.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	url := i.ReleaseURL
	if url == "" {
		url = "https://api.github.com/repos/MaaXYZ/MaaFramework/releases/latest"
	}
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return "", e
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, e := client.Do(req)
	if e != nil {
		return "", e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("release API returned HTTP %d", resp.StatusCode)
	}
	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name, Digest string
			URL          string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if e = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&release); e != nil {
		return "", e
	}
	if release.TagName == "" || filepath.Base(release.TagName) != release.TagName || strings.ContainsAny(release.TagName, "/\\") || release.TagName == ".." {
		return "", fmt.Errorf("invalid release tag")
	}
	osname := map[string]string{"darwin": "macos", "windows": "win", "linux": "linux"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	if osname == "" || arch == "" {
		return "", fmt.Errorf("unsupported runtime platform")
	}
	prefix := "MAA-" + osname + "-" + arch + "-"
	assetURL, digest := "", ""
	for _, a := range release.Assets {
		if strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, ".zip") {
			assetURL = a.URL
			digest = a.Digest
			break
		}
	}
	if assetURL == "" {
		return "", fmt.Errorf("release %s has no %s zip", release.TagName, prefix)
	}
	if e = os.MkdirAll(root, 0700); e != nil {
		return "", e
	}
	stage, e := os.MkdirTemp(root, ".install-*")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(stage)
	archive := filepath.Join(stage, "runtime.zip")
	req, e = http.NewRequestWithContext(ctx, "GET", assetURL, nil)
	if e != nil {
		return "", e
	}
	download, e := client.Do(req)
	if e != nil {
		return "", e
	}
	defer download.Body.Close()
	if download.StatusCode != 200 {
		return "", fmt.Errorf("runtime download HTTP %d", download.StatusCode)
	}
	f, e := os.OpenFile(archive, os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	hash := sha256.New()
	n, e := io.Copy(io.MultiWriter(f, hash), io.LimitReader(download.Body, 2<<30+1))
	ce := f.Close()
	if e != nil {
		return "", e
	}
	if ce != nil {
		return "", ce
	}
	if n > 2<<30 {
		return "", fmt.Errorf("archive exceeds 2GB")
	}
	if digest != "" && digest != "sha256:"+hex.EncodeToString(hash.Sum(nil)) {
		return "", fmt.Errorf("release checksum mismatch")
	}
	dest := filepath.Join(stage, "unpacked")
	if e = extractZip(ctx, archive, dest); e != nil {
		return "", e
	}
	if _, e = FindLibrary(dest, ""); e != nil {
		return "", e
	}
	final := filepath.Join(root, release.TagName)
	if _, e = os.Stat(final); e == nil {
		return "", fmt.Errorf("runtime %s already exists; remove it explicitly to reinstall", final)
	}
	if e = os.Rename(dest, final); e != nil {
		return "", e
	}
	manifest, _ := json.Marshal(map[string]string{"directory": release.TagName, "sha256": hex.EncodeToString(hash.Sum(nil))})
	if e = atomicWrite(filepath.Join(root, "current.json"), manifest); e != nil {
		return "", e
	}
	if i.IncludeOCR {
		if _, e = i.InstallOCR(ctx, root); e != nil {
			return "", e
		}
	}
	return FindLibrary(root, "")
}

func (i Installer) InstallOCR(ctx context.Context, root string) (string, error) {
	client := i.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	base := strings.TrimRight(i.OCRBaseURL, "/")
	if base == "" {
		base = "https://raw.githubusercontent.com/MaaXYZ/MaaCommonAssets/main/OCR/ppocr_v4/zh_cn"
	}
	res := filepath.Join(root, "resource")
	if e := os.MkdirAll(filepath.Join(res, "pipeline"), 0755); e != nil {
		return "", e
	}
	if e := os.MkdirAll(filepath.Join(res, "model", "ocr"), 0755); e != nil {
		return "", e
	}
	if _, e := os.Stat(filepath.Join(res, "pipeline", "default.json")); os.IsNotExist(e) {
		if e = atomicWrite(filepath.Join(res, "pipeline", "default.json"), []byte("{}\n")); e != nil {
			return "", e
		}
	}
	for _, name := range []string{"det.onnx", "rec.onnx", "keys.txt"} {
		req, e := http.NewRequestWithContext(ctx, "GET", base+"/"+name, nil)
		if e != nil {
			return "", e
		}
		resp, e := client.Do(req)
		if e != nil {
			return "", e
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return "", fmt.Errorf("OCR asset %s returned HTTP %d", name, resp.StatusCode)
		}
		data, e := io.ReadAll(io.LimitReader(resp.Body, 128<<20+1))
		resp.Body.Close()
		if e != nil {
			return "", e
		}
		if len(data) == 0 || len(data) > 128<<20 {
			return "", fmt.Errorf("invalid OCR asset size for %s", name)
		}
		if e = atomicWrite(filepath.Join(res, "model", "ocr", name), data); e != nil {
			return "", e
		}
	}
	return res, nil
}
func extractZip(ctx context.Context, path, dest string) error {
	z, e := zip.OpenReader(path)
	if e != nil {
		return e
	}
	defer z.Close()
	var total uint64
	for _, entry := range z.File {
		if e := ctx.Err(); e != nil {
			return e
		}
		name := strings.ReplaceAll(entry.Name, "\\", "/")
		clean := filepath.Clean(filepath.FromSlash(name))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.Contains(clean, ":") || entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe archive entry %q", entry.Name)
		}
		total += entry.UncompressedSize64
		if total > 4<<30 {
			return fmt.Errorf("expanded runtime exceeds 4GB")
		}
		target := filepath.Join(dest, clean)
		if entry.FileInfo().IsDir() {
			if e = os.MkdirAll(target, 0755); e != nil {
				return e
			}
			continue
		}
		if e = os.MkdirAll(filepath.Dir(target), 0755); e != nil {
			return e
		}
		src, e := entry.Open()
		if e != nil {
			return e
		}
		out, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, entry.Mode().Perm()&0755|0600)
		if e != nil {
			src.Close()
			return e
		}
		_, e = io.Copy(out, io.LimitReader(src, int64(entry.UncompressedSize64)+1))
		src.Close()
		ce := out.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	return nil
}

// atomicWrite keeps a cancelled installation from leaving a half-written
// file behind.
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".alice-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
