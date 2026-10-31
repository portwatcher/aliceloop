// Package update finds a newer AliceLoop among the project's GitHub
// releases and puts it in place of the running executable.
//
// A release carries one binary per platform, aliceloop-<version>-<os>-
// <arch>[.exe], and SHA256SUMS (.github/workflows/release.yml). Install
// checks the binary against the release API's digest, or SHA256SUMS when
// the API gives none, before it replaces anything, and replaces the
// executable by two renames, so a failure leaves the old one in place.
// Every request goes to the release API, which serves a private
// repository's releases too when a token is given (Token).
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/maaext"
)

// DefaultRepo is where AliceLoop is released.
const DefaultRepo = "portwatcher/aliceloop"

// Source is a repository's releases.
type Source struct {
	// Repo is owner/name; "" is DefaultRepo.
	Repo string
	// API is the API's root; "" is https://api.github.com (tests: a fake).
	API string
	// Client sends the requests; nil is an http.Client.
	Client maaext.Fetcher
	// Token returns a GitHub token to send, or ""; nil sends none. A
	// private repository's releases need one.
	Token func(context.Context) string
}

// Release is one published release and what this platform installs.
type Release struct {
	Version    string    `json:"version"`
	Tag        string    `json:"tag"`
	Name       string    `json:"name,omitempty"`
	URL        string    `json:"url"`
	Notes      string    `json:"notes,omitempty"`
	Published  time.Time `json:"published"`
	Prerelease bool      `json:"prerelease,omitempty"`
	// Binary is this platform's executable; nil when the release has none.
	Binary *Asset `json:"binary,omitempty"`
	// Sums is SHA256SUMS, nil when absent.
	Sums *Asset `json:"-"`
}

// Asset is one file of a release.
type Asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Digest is the API's "sha256:<hex>", "" when it gives none.
	Digest string `json:"-"`
	// api is the asset's API URL, which downloads with a token too.
	api string
}

// maxNotes bounds the release notes kept for the console.
const maxNotes = 4000

// BinaryName is the release asset of version for this platform.
func BinaryName(version string) string {
	name := fmt.Sprintf("aliceloop-%s-%s-%s", version, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// Latest is the newest published release: drafts are skipped, and
// pre-releases too unless pre is set. Tags that are not versions are
// ignored.
func (s Source) Latest(ctx context.Context, pre bool) (Release, error) {
	var list []struct {
		TagName     string    `json:"tag_name"`
		Name        string    `json:"name"`
		HTMLURL     string    `json:"html_url"`
		Body        string    `json:"body"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		PublishedAt time.Time `json:"published_at"`
		Assets      []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"url"`
		} `json:"assets"`
	}
	if err := s.getJSON(ctx, s.api()+"/repos/"+s.repo()+"/releases?per_page=30", &list); err != nil {
		return Release{}, err
	}
	var best Release
	var bestV semver
	found := false
	for _, r := range list {
		v, ok := parseVersion(r.TagName)
		if r.Draft || (r.Prerelease && !pre) || !ok || (found && v.compare(bestV) <= 0) {
			continue
		}
		version := strings.TrimPrefix(r.TagName, "v")
		rel := Release{Version: version, Tag: r.TagName, Name: r.Name, URL: r.HTMLURL, Notes: r.Body, Published: r.PublishedAt, Prerelease: r.Prerelease}
		if len(rel.Notes) > maxNotes {
			rel.Notes = rel.Notes[:maxNotes] + "…"
		}
		want := BinaryName(version)
		for _, a := range r.Assets {
			asset := &Asset{Name: a.Name, Size: a.Size, Digest: a.Digest, api: a.URL}
			switch a.Name {
			case want:
				rel.Binary = asset
			case "SHA256SUMS":
				rel.Sums = asset
			}
		}
		best, bestV, found = rel, v, true
	}
	if !found {
		return Release{}, fmt.Errorf("%s has no published release", s.repo())
	}
	return best, nil
}

// Check is the newest release for current, pre-releases included only
// when current is one, and whether it is newer than current.
func (s Source) Check(ctx context.Context, current string) (Release, bool, error) {
	r, err := s.Latest(ctx, prerelease(current) && !Dev(current))
	if err != nil {
		return r, false, err
	}
	return r, Newer(r.Version, current), nil
}

func (s Source) repo() string {
	if s.Repo == "" {
		return DefaultRepo
	}
	return s.Repo
}

func (s Source) api() string {
	if s.API == "" {
		return "https://api.github.com"
	}
	return strings.TrimSuffix(s.API, "/")
}

// fetcher sends every request with the API's headers and the token. The
// token goes to the API host alone: the http.Client drops Authorization
// when a download redirects to another host.
func (s Source) fetcher(ctx context.Context, accept string) maaext.Fetcher {
	f := s.Client
	if f == nil {
		f = &http.Client{Timeout: 10 * time.Minute}
	}
	token := ""
	if s.Token != nil {
		token = s.Token(ctx)
	}
	return headerFetcher{f: f, accept: accept, token: token}
}

type headerFetcher struct {
	f      maaext.Fetcher
	accept string
	token  string
}

func (h headerFetcher) Do(req *http.Request) (*http.Response, error) {
	req.Header.Set("Accept", h.accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "aliceloop-update")
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	return h.f.Do(req)
}

// errNotFound explains a 404, which is also what GitHub answers for a
// private repository without a token.
var errNotFound = errors.New("not found (a private repository needs a token: set GH_TOKEN or sign in with gh auth login)")

func (s Source) getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := s.fetcher(ctx, "application/vnd.github+json").Do(req)
	if err != nil {
		return fmt.Errorf("GitHub releases: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("GitHub releases of %s: %w", s.repo(), errNotFound)
	case resp.StatusCode == http.StatusUnauthorized:
		return errors.New("GitHub releases: HTTP 401 (the token was refused; check GH_TOKEN or gh auth status)")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("GitHub releases: HTTP %d (rate limited; try again later or set GH_TOKEN)", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub releases: HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
}
