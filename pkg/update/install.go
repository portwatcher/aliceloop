package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// maxBinary bounds the downloaded executable.
const maxBinary = 512 << 20

// Executable is the running executable's path, links resolved: the file
// Install replaces.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Install downloads r's binary next to exe as exe.new, checks its
// SHA-256, and swaps it in: exe becomes exe.old and exe.new takes its
// name. Windows lets a running executable be renamed, though not
// overwritten or deleted, so this works while exe runs; the running
// process keeps its old image until it exits, and Cleanup removes exe.old
// at the next start. progress receives the "download" and "verify" stages.
func (s Source) Install(ctx context.Context, r Release, exe string, progress maaext.Progress) error {
	if r.Binary == nil {
		return fmt.Errorf("release %s has no %s", r.Tag, BinaryName(r.Version))
	}
	want, err := s.digest(ctx, r)
	if err != nil {
		return err
	}
	next := exe + ".new"
	// A part left by another version would be resumed into a wrong file.
	for _, p := range []string{next, next + ".part"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("cannot write beside %s: %w", exe, err)
		}
	}
	if err := maaext.Download(ctx, s.fetcher(ctx, "application/octet-stream"), r.Binary.api, next, maxBinary, r.Binary.Name, progress); err != nil {
		os.Remove(next + ".part")
		return fmt.Errorf("download %s: %w", r.Binary.Name, err)
	}
	if progress != nil {
		progress("verify", r.Binary.Name, 0, 0)
	}
	sum, err := maaext.FileSHA256(next)
	if err == nil && sum != want {
		err = fmt.Errorf("%s: checksum mismatch (got %s, the release says %s)", r.Binary.Name, sum, want)
	}
	if err == nil {
		err = os.Chmod(next, 0o755)
	}
	if err != nil {
		os.Remove(next)
		return err
	}
	return swap(exe, next)
}

// digest is the binary's expected SHA-256: the API's digest, or the
// binary's line in SHA256SUMS. A release with neither is refused.
func (s Source) digest(ctx context.Context, r Release) (string, error) {
	if d, ok := strings.CutPrefix(r.Binary.Digest, "sha256:"); ok && len(d) == 64 {
		return strings.ToLower(d), nil
	}
	if r.Sums == nil {
		return "", fmt.Errorf("release %s gives no checksum for %s", r.Tag, r.Binary.Name)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.Sums.api, nil)
	if err != nil {
		return "", err
	}
	resp, err := s.fetcher(ctx, "application/octet-stream").Do(req)
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("SHA256SUMS: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", fmt.Errorf("SHA256SUMS: %w", err)
	}
	// sha256sum's lines: "<hex>  <name>", or "<hex> *<name>" in binary mode.
	for _, line := range strings.Split(string(body), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && len(f[0]) == 64 && strings.TrimPrefix(f[1], "*") == r.Binary.Name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS of %s lists no %s", r.Tag, r.Binary.Name)
}

// swap puts next in exe's place and keeps exe as exe.old; a failure puts
// exe back.
func swap(exe, next string) error {
	old := exe + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		// An earlier update's executable still runs (another console);
		// this one is parked beside it under a name of its own.
		old = fmt.Sprintf("%s.%d.old", exe, time.Now().UnixNano())
	}
	if err := os.Rename(exe, old); err != nil {
		os.Remove(next)
		return fmt.Errorf("move %s aside: %w", exe, err)
	}
	if err := os.Rename(next, exe); err != nil {
		if rerr := os.Rename(old, exe); rerr != nil {
			return fmt.Errorf("put the new executable in place: %v; restoring %s also failed: %v (the previous executable is %s)", err, exe, rerr, old)
		}
		os.Remove(next)
		return fmt.Errorf("put the new executable in place: %w", err)
	}
	return nil
}

// Cleanup removes the executables earlier updates replaced (exe.old and
// exe.<n>.old); one another process still runs stays until a later start.
func Cleanup(exe string) {
	dir, base := filepath.Split(exe)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, base+".") && strings.HasSuffix(n, ".old") {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

// Relaunch starts exe with args and does not wait for it: the console
// that installed an update starts the new executable as it exits.
func Relaunch(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
