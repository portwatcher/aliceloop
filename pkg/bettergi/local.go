package bettergi

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// fileName turns a route or strategy name into a portable file name: no
// path separators, Windows-reserved characters or names, trailing dots or
// spaces, at most 120 characters. An empty result uses fallback.
func fileName(name, fallback string) string {
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) || r == utf8.RuneError {
			r = '_'
		}
		b.WriteRune(r)
	}
	s := strings.TrimRightFunc(b.String(), func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	if s == "" || strings.Trim(s, ".") == "" {
		return fallback
	}
	upper := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	switch upper {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		s = "_" + s
	}
	return s
}

// gitHead reads the checked-out commit without running git; empty when the
// directory is not a plain checkout.
func gitHead(dir string) string {
	gitDir := filepath.Join(dir, ".git")
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: ")
	if !ok {
		return strings.TrimSpace(string(head))
	}
	if b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(ref))); err == nil {
		return strings.TrimSpace(string(b))
	}
	f, err := os.Open(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if sha, name, ok := strings.Cut(sc.Text(), " "); ok && name == ref {
			return sha
		}
	}
	return ""
}

// licenseOf names the license file at the root of a source checkout, or
// says there is none.
func licenseOf(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "unknown: " + err.Error()
	}
	for _, e := range entries {
		n := strings.ToUpper(e.Name())
		if !e.IsDir() && (strings.HasPrefix(n, "LICENSE") || strings.HasPrefix(n, "LICENCE") || strings.HasPrefix(n, "COPYING")) {
			first := ""
			if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
				for _, l := range strings.Split(string(b), "\n") {
					if l = strings.TrimSpace(l); l != "" {
						first = l
						break
					}
				}
			}
			return e.Name() + ": " + first
		}
	}
	return "none"
}

// discoverMap looks for the owner's Teyvat map image under dir: image files
// whose name contains "teyvat", preferring the 2048-scale one. BetterGI's
// SIFT feature files (*_SIFT.kp.bin, *_SIFT.mat.png) are listed separately.
// Nothing is copied; the chosen image is hashed so a recipe can pin it.
func discoverMap(dir string) (ExternalFile, []string, error) {
	ext := ExternalFile{ID: TeyvatMapID, Kind: recipe.KindWorldMap, Status: NotSupplied,
		Reason: "BetterGI's Teyvat map image is game artwork and a BetterGI build output; the pack never contains it. Pass --map with your local BetterGI map directory, then place the image in the recipe as this world_map attachment."}
	if dir == "" {
		return ext, nil, nil
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		ext.Reason = dir + " is not a directory. " + ext.Reason
		return ext, nil, nil
	}
	var images, features []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n := strings.ToLower(d.Name())
		switch {
		case strings.Contains(n, "_sift."):
			features = append(features, filepath.ToSlash(p))
		case strings.Contains(n, "teyvat") && isImage(n):
			images = append(images, filepath.ToSlash(p))
		}
		return nil
	})
	if err != nil {
		return ext, nil, err
	}
	sort.Strings(images)
	sort.Strings(features)
	chosen := images
	if len(chosen) > 1 {
		var scaled []string
		for _, p := range chosen {
			if strings.Contains(filepath.Base(p), "2048") {
				scaled = append(scaled, p)
			}
		}
		chosen = scaled
	}
	switch len(chosen) {
	case 0:
		ext.Candidates = images
		if len(images) > 0 {
			ext.Status, ext.Reason = Ambiguous, "several Teyvat images and none at the 2048 block scale; name the right one by keeping only it in --map"
		} else {
			ext.Reason = "no Teyvat map image under " + dir + ". " + ext.Reason
		}
	case 1:
		sum, err := hashFile(chosen[0])
		if err != nil {
			return ext, nil, err
		}
		ext.Status, ext.Path, ext.SHA256 = Supplied, abs(chosen[0]), sum
		ext.Reason = "the owner's local file; copy it into the recipe as this world_map attachment, never into a shared pack"
	default:
		ext.Status, ext.Candidates = Ambiguous, chosen
		ext.Reason = "several 2048-scale Teyvat images; keep only the right one in --map"
	}
	return ext, features, nil
}

func isImage(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".bmp", ".tif", ".tiff":
		return true
	}
	return false
}

func hashFile(p string) (string, error) {
	f, err := os.Open(p)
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

// compareVersions compares BetterGI versions "major.minor.patch[-pre]":
// numeric parts first, then a release above any prerelease of it, then
// prereleases as strings. ok is false when either is unreadable.
func compareVersions(a, b string) (int, bool) {
	pa, prea, oka := parseVersion(a)
	pb, preb, okb := parseVersion(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	switch {
	case prea == preb:
		return 0, true
	case prea == "":
		return 1, true
	case preb == "":
		return -1, true
	case prea < preb:
		return -1, true
	}
	return 1, true
}

func parseVersion(v string) ([3]int, string, bool) {
	var out [3]int
	core, pre, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(v), "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return out, "", false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, "", false
		}
		out[i] = n
	}
	return out, pre, true
}
