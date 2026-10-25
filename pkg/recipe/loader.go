package recipe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func Parse(data []byte) (*Recipe, error) {
	var r Recipe
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&r); err != nil {
		return nil, fmt.Errorf("decode recipe: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("recipe must contain exactly one document")
	}
	r.Defaults()
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}
func Load(path string) (*Recipe, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	r, e := Parse(b)
	if e == nil {
		for key, roi := range r.Perception.ROIs {
			if roi.Template != "" && !filepath.IsAbs(roi.Template) {
				roi.Template = filepath.Join(filepath.Dir(path), roi.Template)
				r.Perception.ROIs[key] = roi
			}
		}
	}
	return r, e
}
func Save(path string, r *Recipe) error {
	if err := r.Validate(); err != nil {
		return err
	}
	b, e := yaml.Marshal(r)
	if e != nil {
		return e
	}
	return AtomicWrite(path, b)
}

// AtomicWrite keeps a cancelled run from leaving a half-written checkpoint.
func AtomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".alice-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}

type Progress struct {
	RecipeHash       string                     `json:"recipe_hash"`
	Visited          []string                   `json:"visited"`
	TaskIndex        int                        `json:"task_index"`
	StageIndex       int                        `json:"stage_index,omitempty"`
	RepeatIterations map[string]int             `json:"repeat_iterations,omitempty"`
	NumericSnapshots map[string]NumericSnapshot `json:"numeric_snapshots,omitempty"`
	GroupEntries     map[string]GroupEntry      `json:"group_entries,omitempty"`
}

func SaveProgress(path string, p Progress) error {
	b, e := json.MarshalIndent(p, "", "  ")
	if e != nil {
		return e
	}
	return AtomicWrite(path, b)
}
func LoadProgress(path string) (Progress, error) {
	var p Progress
	b, e := os.ReadFile(path)
	if e == nil {
		e = json.Unmarshal(b, &p)
	}
	return p, e
}
