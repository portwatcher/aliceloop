// Package depstest is a fake MaaFramework release source for tests: the
// release API, the platform's runtime archive, the OCR models and a
// classifier model, served from memory through the installer's Fetcher
// interface, with every request recorded and failures on demand. It
// imports nothing of AliceLoop but the dependency-free classifier table
// type, so pkg/maaext's own tests can use it.
package depstest

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/classifier"
)

// URLs the fake answers.
const (
	ReleaseURL = "https://fake.test/repos/MaaXYZ/MaaFramework/releases/latest"
	OCRBaseURL = "https://fake.test/ocr"
	ModelURL   = "https://fake.test/models/fake_flash.zip"
	Tag        = "v9.9.9"
)

// Library is the native library's file name on this platform.
func Library() string {
	switch runtime.GOOS {
	case "windows":
		return "MaaFramework.dll"
	case "darwin":
		return "libMaaFramework.dylib"
	}
	return "libMaaFramework.so"
}

// AssetName is the runtime archive's name for this platform.
func AssetName() string {
	osname := map[string]string{"darwin": "macos", "windows": "win", "linux": "linux"}[runtime.GOOS]
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	return "MAA-" + osname + "-" + arch + "-" + Tag + ".zip"
}

// LibraryContent is what the fake library file holds.
const LibraryContent = "fixture library"

// Request is one request the fake answered.
type Request struct {
	Path, Range string
}

// Source is the fake. Fail makes the next requests for a path answer
// with that HTTP status (or, for -1, a connection error); Cut makes the
// next request for a path send only that many bytes of the body, then
// fail. Each entry is used once per request and removed when it reaches 0
// uses.
type Source struct {
	mu       sync.Mutex
	files    map[string][]byte
	requests []Request
	fail     map[string][]int
	cut      map[string]int64
}

// Fixture classifier content.
const (
	ModelONNX   = "fixture onnx model"
	ModelLabels = "idx,label\r\n00,none\r\n01,red\r\n02,yellow\r\n"
)

// Classifier is the table entry of the fake classifier model ModelURL
// serves.
func Classifier() classifier.Model {
	z := modelArchive()
	return classifier.Model{Name: "fake_flash", Title: "fixture flash", URL: ModelURL,
		ZipSHA256: hexSum([]byte(z)), ZipSize: int64(len(z)),
		ONNX: "model.onnx", ONNXSHA256: hexSum([]byte(ModelONNX)), ONNXSize: int64(len(ModelONNX)),
		LabelsCSV: "labels.csv", LabelsSHA256: hexSum([]byte(ModelLabels)), Labels: []string{"none", "red", "yellow"}}
}

func modelArchive() string {
	return string(Archive(map[string]string{"model.onnx": ModelONNX, "labels.csv": ModelLabels}))
}

func hexSum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// New is a release with a runtime archive (the library and one more
// file), the three OCR models and the classifier model.
func New() *Source {
	s := &Source{files: map[string][]byte{}, fail: map[string][]int{}, cut: map[string]int64{}}
	s.files["/assets/"+AssetName()] = Archive(map[string]string{"bin/" + Library(): LibraryContent, "bin/MaaToolkit.data": strings.Repeat("toolkit ", 4096)})
	for _, name := range []string{"det.onnx", "rec.onnx", "keys.txt"} {
		s.files["/ocr/"+name] = []byte("ocr fixture " + name)
	}
	s.files[strings.TrimPrefix(ModelURL, "https://fake.test")] = []byte(modelArchive())
	return s
}

// Archive is a zip of name → content, the same bytes for the same files.
func Archive(files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		content := files[name]
		f, err := w.Create(name)
		if err != nil {
			panic(err)
		}
		f.Write([]byte(content))
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// Asset is the runtime archive's bytes.
func (s *Source) Asset() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files["/assets/"+AssetName()]
}

// Fail queues statuses for the next requests of path ("/assets/…",
// "/ocr/…", "/models/…" or "/release"); -1 is a connection error.
func (s *Source) Fail(path string, statuses ...int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[path] = append(s.fail[path], statuses...)
}

// Cut makes the next response for path break after n bytes.
func (s *Source) Cut(path string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cut[path] = n
}

// Requests are the requests answered so far.
func (s *Source) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// Count is how many requests were answered.
func (s *Source) Count() int { return len(s.Requests()) }

func (s *Source) Do(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	path := strings.TrimPrefix(req.URL.String(), "https://fake.test")
	if path == strings.TrimPrefix(ReleaseURL, "https://fake.test") {
		path = "/release"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, Request{Path: path, Range: req.Header.Get("Range")})
	if q := s.fail[path]; len(q) > 0 {
		status := q[0]
		s.fail[path] = q[1:]
		if status < 0 {
			return nil, errors.New("connection refused (fake)")
		}
		return respond(req, status, []byte("failure"), -1), nil
	}
	if path == "/release" {
		asset := s.files["/assets/"+AssetName()]
		sum := sha256.Sum256(asset)
		b, _ := json.Marshal(map[string]any{"tag_name": Tag, "assets": []any{map[string]any{
			"name": AssetName(), "size": len(asset), "digest": "sha256:" + hex.EncodeToString(sum[:]),
			"browser_download_url": "https://fake.test/assets/" + AssetName()}}})
		return respond(req, http.StatusOK, b, -1), nil
	}
	data, ok := s.files[path]
	if !ok {
		return respond(req, http.StatusNotFound, []byte("not found"), -1), nil
	}
	status, from := http.StatusOK, int64(0)
	if r := req.Header.Get("Range"); strings.HasPrefix(r, "bytes=") && strings.HasSuffix(r, "-") {
		n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(r, "bytes="), "-"), 10, 64)
		if err == nil && n >= int64(len(data)) {
			return respond(req, http.StatusRequestedRangeNotSatisfiable, nil, -1), nil
		}
		if err == nil {
			status, from = http.StatusPartialContent, n
		}
	}
	body := data[from:]
	cut := int64(-1)
	if n, ok := s.cut[path]; ok {
		delete(s.cut, path)
		cut = n
	}
	return respond(req, status, body, cut), nil
}

func respond(req *http.Request, status int, body []byte, cut int64) *http.Response {
	var r io.Reader = bytes.NewReader(body)
	if cut >= 0 && cut < int64(len(body)) {
		r = io.MultiReader(bytes.NewReader(body[:cut]), errReader{})
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status), Body: io.NopCloser(r), ContentLength: int64(len(body)), Header: http.Header{}, Request: req}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
