// Package classifier lists the image classifier models AliceLoop installs
// for Maa's NeuralNetworkClassify recognition. A model is never shipped
// with AliceLoop: `aliceloop runtime install` downloads it from its
// publisher's release, checks it against the digests pinned here and
// places it where Maa resolves a classify node's model, under the
// runtime's resource directory. Recipes name a model by Name; its labels
// here are the default class names a recipe's expected labels index.
//
// The package imports nothing of AliceLoop, so the recipe schema and the
// installer share one table.
package classifier

import "regexp"

// Dir is where Maa looks for a NeuralNetworkClassify model, relative to a
// resource directory.
const Dir = "model/classify"

// Model is one installable classifier: a zip release asset holding the
// ONNX model and its labels.csv.
type Model struct {
	// Name is what a recipe's classify block names; the model is
	// installed as Dir/Name.onnx.
	Name string
	// Title and Source say what it is and where it comes from, for doctor
	// and the docs.
	Title, Source string
	// URL is the zip release asset; ZipSHA256 its digest, ZipSize its
	// bound.
	URL       string
	ZipSHA256 string
	ZipSize   int64
	// ONNX is the model's entry in the zip, ONNXSHA256 and ONNXSize the
	// installed file's digest and size (the size is what a fast check
	// compares).
	ONNX       string
	ONNXSHA256 string
	ONNXSize   int64
	// LabelsCSV is the labels' entry in the zip (idx,label rows), pinned
	// by LabelsSHA256 and checked against Labels at installation.
	LabelsCSV    string
	LabelsSHA256 string
	// Labels are the class names by output index.
	Labels []string
}

// File is the model's file name under Dir.
func (m Model) File() string { return m.Name + ".onnx" }

// Models are the classifiers `runtime install` installs.
var Models = []Model{{
	Name:  "zzz_flash",
	Title: "Zenless Zone Zero parry/dodge flash (yolov8n-640-flash-20250921)",
	// ZenlessZoneZero-OneDragon (GPL-3.0) trains it; OneDragon-YOLO
	// publishes it (2026-10-31: that repository has no license file).
	Source:       "https://github.com/OneDragon-Anything/OneDragon-YOLO/releases/tag/zzz_model",
	URL:          "https://github.com/OneDragon-Anything/OneDragon-YOLO/releases/download/zzz_model/yolov8n-640-flash-20250921.zip",
	ZipSHA256:    "7985899ad431d7841c5e9294d7ea7e516e0d2ee59f4c5b53d7c82424a44b964a",
	ZipSize:      5113108,
	ONNX:         "model.onnx",
	ONNXSHA256:   "cdd4ffc7a4610321724e6acd43032cc95b8f8431deba3d4c5849c335d4dc08a0",
	ONNXSize:     5772841,
	LabelsCSV:    "labels.csv",
	LabelsSHA256: "d0840043a15377fbeba8ea04fed6860b810656da79d6c3dd82bf524d3e62954a",
	Labels:       []string{"none", "red", "yellow"},
}}

// Lookup finds a model of the table by name.
func Lookup(name string) (Model, bool) {
	for _, m := range Models {
		if m.Name == name {
			return m, true
		}
	}
	return Model{}, false
}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_\-]{0,63}$`)

// ValidName reports whether name can name a model: lowercase letters,
// digits, '_' and '-', so it is a plain file name on every platform.
func ValidName(name string) bool { return nameRE.MatchString(name) }
