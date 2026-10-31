package maaext

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/classifier"
)

// maxClassifierZip bounds a model archive whose table entry gives no size.
const maxClassifierZip = 256 << 20

// maxLabelsCSV bounds a model's labels.csv.
const maxLabelsCSV = 64 << 10

// ClassifierPath is where model m is installed under the resource
// directory res: where Maa resolves a NeuralNetworkClassify node's model.
func ClassifierPath(res string, m classifier.Model) string {
	return filepath.Join(res, filepath.FromSlash(classifier.Dir), m.File())
}

// ClassifierOK reports whether model m is installed under res at the size
// its table entry pins; like VerifyOCR it reads no content, so it is fast
// enough for every check. InstallClassifiers checks the digest.
func ClassifierOK(res string, m classifier.Model) bool {
	info, err := os.Stat(ClassifierPath(res, m))
	return err == nil && !info.IsDir() && info.Size() > 0 && (m.ONNXSize == 0 || info.Size() == m.ONNXSize)
}

// VerifyClassifiers checks the classifier models under root/resource and
// names those missing or damaged.
func VerifyClassifiers(root string, models []classifier.Model) error {
	res := filepath.Join(root, "resource")
	var bad []string
	for _, m := range models {
		if !ClassifierOK(res, m) {
			bad = append(bad, classifier.Dir+"/"+m.File())
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("missing or damaged: %s", strings.Join(bad, ", "))
	}
	return nil
}

func (i Installer) classifiers() []classifier.Model {
	if i.Classifiers == nil {
		return classifier.Models
	}
	return i.Classifiers
}

// InstallClassifiers installs the classifier models (Installer.Classifiers,
// default classifier.Models) into root/resource, downloading only those
// VerifyClassifiers would reject. Each archive must match its pinned
// SHA-256, and the model and labels it holds theirs; nothing else in the
// archive is unpacked.
func (i Installer) InstallClassifiers(ctx context.Context, root string) (string, error) {
	res := filepath.Join(root, "resource")
	for _, m := range i.classifiers() {
		if ClassifierOK(res, m) {
			continue
		}
		if !classifier.ValidName(m.Name) {
			return "", fmt.Errorf("invalid classifier model name %q", m.Name)
		}
		if err := i.installClassifier(ctx, root, m); err != nil {
			return "", fmt.Errorf("classifier model %s: %w", m.Name, err)
		}
	}
	// Maa loads a resource directory only with a pipeline directory in it.
	if _, err := os.Stat(filepath.Join(res, "pipeline", "default.json")); err != nil {
		if err = atomicWrite(filepath.Join(res, "pipeline", "default.json"), []byte("{}\n")); err != nil {
			return "", err
		}
	}
	return res, nil
}

func (i Installer) installClassifier(ctx context.Context, root string, m classifier.Model) error {
	if m.ONNXSize <= 0 || m.ONNXSHA256 == "" || m.ZipSHA256 == "" {
		return fmt.Errorf("the table pins no size or digest")
	}
	limit := m.ZipSize
	if limit <= 0 {
		limit = maxClassifierZip
	}
	label := "classifier model " + m.Name
	// Kept between tries in .downloads, so a failed installation resumes.
	archive := filepath.Join(root, ".downloads", m.Name+".zip")
	for try := 1; ; try++ {
		if _, err := os.Stat(archive); err != nil {
			i.Progress.report("models", label, 0, 0)
			if err = download(ctx, i.client(), m.URL, archive, limit, label, i.Progress); err != nil {
				return err
			}
		}
		sum, err := fileSHA256(archive)
		if err != nil {
			return err
		}
		if sum == m.ZipSHA256 {
			break
		}
		os.Remove(archive)
		if try == 2 {
			return fmt.Errorf("archive checksum mismatch: got %s, want %s", sum, m.ZipSHA256)
		}
	}
	i.Progress.report("models", "checking "+label, 0, 0)
	model, err := readClassifierArchive(archive, m)
	if err != nil {
		// The pinned archive holds something else: the table is wrong.
		os.Remove(archive)
		return err
	}
	if err = atomicWrite(ClassifierPath(filepath.Join(root, "resource"), m), model); err != nil {
		return err
	}
	os.Remove(archive)
	os.Remove(filepath.Dir(archive)) // only when empty
	return nil
}

// readClassifierArchive reads m's model and labels from the zip at path
// by their exact entry names, bounded by the pinned sizes, checks both
// digests and the labels, and returns the model's bytes.
func readClassifierArchive(path string, m classifier.Model) ([]byte, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer z.Close()
	model, err := zipEntry(z, m.ONNX, m.ONNXSize)
	if err != nil {
		return nil, err
	}
	if got := sha256Hex(model); got != m.ONNXSHA256 {
		return nil, fmt.Errorf("%s checksum mismatch: got %s, want %s", m.ONNX, got, m.ONNXSHA256)
	}
	if m.LabelsCSV == "" {
		return model, nil
	}
	csvData, err := zipEntry(z, m.LabelsCSV, maxLabelsCSV)
	if err != nil {
		return nil, err
	}
	if m.LabelsSHA256 != "" && sha256Hex(csvData) != m.LabelsSHA256 {
		return nil, fmt.Errorf("%s checksum mismatch", m.LabelsCSV)
	}
	labels, err := parseLabels(csvData)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.LabelsCSV, err)
	}
	if !slices.Equal(labels, m.Labels) {
		return nil, fmt.Errorf("%s names %v, the table %v", m.LabelsCSV, labels, m.Labels)
	}
	return model, nil
}

// zipEntry reads the regular file name from z, refusing one larger than
// limit.
func zipEntry(z *zip.ReadCloser, name string, limit int64) ([]byte, error) {
	for _, f := range z.File {
		if f.Name != name {
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, fmt.Errorf("archive entry %s is not a regular file", name)
		}
		if f.UncompressedSize64 > uint64(limit) {
			return nil, fmt.Errorf("archive entry %s has %d bytes, more than %d", name, f.UncompressedSize64, limit)
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("archive entry %s exceeds %d bytes", name, limit)
		}
		return b, nil
	}
	return nil, fmt.Errorf("archive has no %s", name)
}

// parseLabels reads labels.csv rows "idx,label" (a header row "idx,label"
// first) into class names by index.
func parseLabels(b []byte) ([]string, error) {
	rows, err := csv.NewReader(bytes.NewReader(b)).ReadAll()
	if err != nil {
		return nil, err
	}
	var out []string
	for i, row := range rows {
		if len(row) != 2 {
			return nil, fmt.Errorf("row %d has %d fields, not 2", i+1, len(row))
		}
		if i == 0 && row[0] == "idx" {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(row[0], "%d", &idx); err != nil || idx != len(out) {
			return nil, fmt.Errorf("row %d: index %q is not %d", i+1, row[0], len(out))
		}
		out = append(out, strings.TrimSpace(row[1]))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no labels")
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
