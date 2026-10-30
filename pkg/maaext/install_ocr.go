package maaext

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ocrModels are the PaddleOCR files a Maa resource needs under model/ocr.
var ocrModels = []string{"det.onnx", "rec.onnx", "keys.txt"}

// ocrManifest, under the runtime directory, records the models' sizes.
const ocrManifest = "ocr.json"

// maxOCRModel bounds one model file.
const maxOCRModel = 128 << 20

// OCRVersion names the models InstallOCR downloads by default.
const OCRVersion = "PaddleOCR v4 zh_cn"

// VerifyOCR checks the OCR resource under root: the pipeline file and
// every model present, non-empty and at the size the installation
// recorded. It names the files that are not.
func VerifyOCR(root string) error {
	res := filepath.Join(root, "resource")
	var bad []string
	if _, err := os.Stat(filepath.Join(res, "pipeline", "default.json")); err != nil {
		bad = append(bad, "pipeline/default.json")
	}
	sizes := ocrSizes(root)
	for _, name := range ocrModels {
		if !ocrFileOK(filepath.Join(res, "model", "ocr", name), sizes[name]) {
			bad = append(bad, "model/ocr/"+name)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("missing or damaged: %s", strings.Join(bad, ", "))
	}
	return nil
}

func ocrSizes(root string) map[string]int64 {
	sizes := map[string]int64{}
	if b, err := os.ReadFile(filepath.Join(root, ocrManifest)); err == nil {
		json.Unmarshal(b, &sizes)
	}
	return sizes
}

func ocrFileOK(path string, want int64) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0 && (want == 0 || info.Size() == want)
}

// InstallOCR installs the MaaCommonAssets PaddleOCR models into
// root/resource, downloading only the files VerifyOCR would reject.
func (i Installer) InstallOCR(ctx context.Context, root string) (string, error) {
	base := strings.TrimRight(i.OCRBaseURL, "/")
	if base == "" {
		base = "https://raw.githubusercontent.com/MaaXYZ/MaaCommonAssets/main/OCR/ppocr_v4/zh_cn"
	}
	res := filepath.Join(root, "resource")
	if _, err := os.Stat(filepath.Join(res, "pipeline", "default.json")); err != nil {
		if err = atomicWrite(filepath.Join(res, "pipeline", "default.json"), []byte("{}\n")); err != nil {
			return "", err
		}
	}
	sizes := ocrSizes(root)
	changed := false
	for _, name := range ocrModels {
		path := filepath.Join(res, "model", "ocr", name)
		if ocrFileOK(path, sizes[name]) {
			continue
		}
		os.Remove(path)
		i.Progress.report("ocr", "OCR model "+name, 0, 0)
		if err := download(ctx, i.client(), base+"/"+name, path, maxOCRModel, "OCR model "+name, i.Progress); err != nil {
			return "", err
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if info.Size() == 0 {
			os.Remove(path)
			return "", fmt.Errorf("OCR model %s is empty", name)
		}
		sizes[name] = info.Size()
		changed = true
	}
	if changed {
		b, _ := json.Marshal(sizes)
		if err := atomicWrite(filepath.Join(root, ocrManifest), b); err != nil {
			return "", err
		}
	}
	return res, nil
}
