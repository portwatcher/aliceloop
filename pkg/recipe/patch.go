package recipe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// ApplyPatch adapts actions and observations while retaining a calibrated
// target, route, stage completion conditions, and unrelated choices. Omission
// retains a field; removing a choice requires an explicit ID.
func ApplyPatch(base *Recipe, data []byte) (*Recipe, error) {
	if base == nil {
		return nil, fmt.Errorf("a base recipe is required")
	}
	if err := base.Validate(); err != nil {
		return nil, err
	}
	var patch struct {
		Choices       []Choice       `yaml:"choices"`
		RemoveChoices []string       `yaml:"remove_choices"`
		ROIs          map[string]ROI `yaml:"rois"`
		Knowledge     *Knowledge     `yaml:"knowledge"`
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if err := d.Decode(&patch); err != nil {
		return nil, fmt.Errorf("decode recipe patch: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("recipe patch must contain exactly one document")
	}
	if len(patch.Choices)+len(patch.RemoveChoices)+len(patch.ROIs) == 0 && patch.Knowledge == nil {
		return nil, fmt.Errorf("recipe patch contains no changes")
	}
	// Clone before applying maps/slices so failed or successful adaptations
	// never mutate the caller's calibrated recipe.
	raw, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	var out Recipe
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	existing := map[string]Choice{}
	for _, c := range base.Choices {
		existing[c.ID] = c
	}
	changed := map[string]bool{}
	removed := map[string]bool{}
	for _, id := range patch.RemoveChoices {
		if _, ok := existing[id]; !ok || removed[id] {
			return nil, fmt.Errorf("invalid or duplicate removed choice %q", id)
		}
		removed[id] = true
	}
	out.Choices = nil
	for _, c := range patch.Choices {
		if changed[c.ID] || removed[c.ID] {
			return nil, fmt.Errorf("duplicate or removed override %q", c.ID)
		}
		if old, ok := existing[c.ID]; ok && c.Stage == "" {
			c.Stage = old.Stage
		}
		changed[c.ID] = true
		out.Choices = append(out.Choices, c)
	}
	// Explicit edits have priority. Untouched choices keep their relative
	// order, so a new specific rule can precede the baseline fallback.
	for _, c := range base.Choices {
		if !changed[c.ID] && !removed[c.ID] {
			out.Choices = append(out.Choices, c)
		}
	}
	if out.Perception.ROIs == nil {
		out.Perception.ROIs = map[string]ROI{}
	}
	for name, roi := range patch.ROIs {
		out.Perception.ROIs[name] = roi
	}
	if patch.Knowledge != nil {
		out.Knowledge = *patch.Knowledge
	}
	if err := out.Validate(); err != nil {
		return nil, fmt.Errorf("invalid adapted recipe: %w", err)
	}
	return &out, nil
}
