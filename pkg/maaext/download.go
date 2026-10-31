package maaext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Fetcher is everything the installer asks of the network: *http.Client,
// or a fake release source in tests.
type Fetcher interface {
	Do(req *http.Request) (*http.Response, error)
}

// Progress receives an installation's stage ("release", "download",
// "extract", "ocr", "models"), a message for a person, and the bytes done
// of total (total 0 when unknown).
type Progress func(stage, message string, done, total int64)

func (p Progress) report(stage, message string, done, total int64) {
	if p != nil {
		p(stage, message, done, total)
	}
}

// downloadAttempts bounds the tries of one file; each later try resumes
// from what the earlier ones wrote.
const downloadAttempts = 4

// retryDelay is the pause before the next try; tests shorten it.
var retryDelay = func(attempt int) time.Duration { return time.Duration(attempt) * time.Second }

// errPermanent marks a download failure a retry cannot fix (HTTP 4xx, a
// file larger than its limit).
type errPermanent struct{ error }

func (e errPermanent) Unwrap() error { return e.error }

// Download is download for other installers (pkg/update): f adds any
// header the source needs, and every retry goes through it again.
func Download(ctx context.Context, f Fetcher, url, dest string, limit int64, label string, progress Progress) error {
	return download(ctx, f, url, dest, limit, label, progress)
}

// download fetches url to dest through a sibling dest+".part": a try that
// fails keeps the part, and the next one asks for the rest with a Range
// request (a server that ignores it sends the whole file again). The part
// becomes dest by one rename once complete, so dest is never half written.
// limit bounds the file's size.
func download(ctx context.Context, f Fetcher, url, dest string, limit int64, label string, progress Progress) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	part := dest + ".part"
	var last error
	for attempt := 1; attempt <= downloadAttempts; attempt++ {
		if attempt > 1 {
			progress.report("download", fmt.Sprintf("%s: retrying after %v", label, last), 0, 0)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelay(attempt - 1)):
			}
		}
		last = fetchPart(ctx, f, url, part, limit, label, progress)
		if last == nil {
			return os.Rename(part, dest)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var perm errPermanent
		if errors.As(last, &perm) {
			return last
		}
	}
	return fmt.Errorf("%s: %w", label, last)
}

// fetchPart appends the rest of url to part.
func fetchPart(ctx context.Context, f Fetcher, url, part string, limit int64, label string, progress Progress) error {
	have := int64(0)
	if info, err := os.Stat(part); err == nil {
		have = info.Size()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return errPermanent{err}
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := f.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	total := int64(0)
	switch {
	case resp.StatusCode == http.StatusPartialContent && have > 0:
		flags |= os.O_APPEND
		if resp.ContentLength >= 0 {
			total = have + resp.ContentLength
		}
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		// The part already holds the whole file (or more, if the file
		// changed); the caller's checksum or format check decides.
		return nil
	case resp.StatusCode == http.StatusOK:
		flags |= os.O_TRUNC
		have = 0
		total = max(resp.ContentLength, 0)
	case resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests:
		return errPermanent{fmt.Errorf("%s: HTTP %d", label, resp.StatusCode)}
	default:
		return fmt.Errorf("%s: HTTP %d", label, resp.StatusCode)
	}
	if total > limit {
		return errPermanent{fmt.Errorf("%s: %d bytes exceeds the %d byte limit", label, total, limit)}
	}
	out, err := os.OpenFile(part, flags, 0o600)
	if err != nil {
		return errPermanent{err}
	}
	w := &countingWriter{w: out, n: have, total: total, label: label, progress: progress}
	_, err = io.Copy(w, io.LimitReader(resp.Body, limit-have+1))
	cerr := out.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if w.n > limit {
		os.Remove(part)
		return errPermanent{fmt.Errorf("%s exceeds the %d byte limit", label, limit)}
	}
	if total > 0 && w.n != total {
		return fmt.Errorf("%s: got %d of %d bytes", label, w.n, total)
	}
	progress.report("download", label, w.n, max(total, w.n))
	return nil
}

// countingWriter reports a download's bytes about every 256 KiB.
type countingWriter struct {
	w        io.Writer
	n, total int64
	reported int64
	label    string
	progress Progress
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.n-c.reported >= 256<<10 {
		c.reported = c.n
		c.progress.report("download", c.label, c.n, c.total)
	}
	return n, err
}

// assetName is the last path element of a download URL, for labels.
func assetName(url string) string {
	if i := strings.LastIndexByte(url, '/'); i >= 0 {
		url = url[i+1:]
	}
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i]
	}
	return url
}
