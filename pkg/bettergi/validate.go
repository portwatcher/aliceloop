package bettergi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Validate reads a pack strictly and checks it the way recipe.Load checks a
// recipe's attachments: ids, kinds, clean paths, hashes, route and frame
// files against their node types and each other, plus the manifest's own
// references. A route whose move modes the engine has not implemented is
// valid (its gaps say so); any other route error is not.
func Validate(dir string) (*Manifest, error) {
	var m Manifest
	if err := decodeStrict(filepath.Join(dir, ManifestFile), &m); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if m.Version != PackVersion {
		return nil, fmt.Errorf("pack version must be %s", PackVersion)
	}
	kinds := map[string]string{}
	for _, x := range m.External {
		if !validNodeName(x.ID) || kinds[x.ID] != "" {
			return nil, fmt.Errorf("external file needs a unique id: %+v", x)
		}
		if x.Kind != recipe.KindWorldMap && x.Kind != recipe.KindMapFeatures && x.Kind != recipe.KindImage {
			return nil, fmt.Errorf("external file %s has kind %q", x.ID, x.Kind)
		}
		if x.Status != Supplied && x.Status != NotSupplied && x.Status != Ambiguous || x.Status == Supplied && len(x.SHA256) != 64 {
			return nil, fmt.Errorf("external file %s has status %q without a matching hash", x.ID, x.Status)
		}
		kinds[x.ID] = x.Kind
	}
	for _, a := range m.Attachments {
		if !validNodeName(a.ID) || kinds[a.ID] != "" {
			return nil, fmt.Errorf("attachment needs a unique id: %+v", a)
		}
		if a.Kind != recipe.KindRoute && a.Kind != recipe.KindMapFrame {
			return nil, fmt.Errorf("attachment %s has kind %q; a BetterGI pack carries only routes and map frames", a.ID, a.Kind)
		}
		if err := checkFile(dir, a.Path, a.SHA256); err != nil {
			return nil, fmt.Errorf("attachment %s: %w", a.ID, err)
		}
		kinds[a.ID] = a.Kind
	}
	files := map[string]string{}
	for _, f := range m.Files {
		if err := checkFile(dir, f.Path, f.SHA256); err != nil {
			return nil, err
		}
		files[f.Path] = f.Kind
	}
	routes := map[string]node.Route{}
	for _, a := range m.Attachments {
		switch a.Kind {
		case recipe.KindMapFrame:
			var f node.MapFrame
			if err := decodeStrict(filepath.Join(dir, filepath.FromSlash(a.Path)), &f); err != nil {
				return nil, fmt.Errorf("map frame %s: %w", a.ID, err)
			}
			if err := f.Validate(); err != nil {
				return nil, err
			}
			if f.ID != a.ID || kinds[f.Image] != recipe.KindWorldMap {
				return nil, fmt.Errorf("map frame %s must declare its own id and a world_map image", a.ID)
			}
		case recipe.KindRoute:
			var r node.Route
			if err := decodeStrict(filepath.Join(dir, filepath.FromSlash(a.Path)), &r); err != nil {
				return nil, fmt.Errorf("route %s: %w", a.ID, err)
			}
			if err := r.Validate(); err != nil && !errors.Is(err, node.ErrNotImplemented) {
				return nil, err
			}
			if r.ID != a.ID {
				return nil, fmt.Errorf("route file %s declares id %s", a.ID, r.ID)
			}
			if r.Frame != "" && kinds[r.Frame] != recipe.KindMapFrame {
				return nil, fmt.Errorf("route %s names %q, which is not a map_frame attachment", r.ID, r.Frame)
			}
			routes[a.ID] = r
		}
	}
	return &m, m.checkEntries(routes, files)
}

func (m Manifest) checkEntries(routes map[string]node.Route, files map[string]string) error {
	nodes := map[string]bool{}
	for _, n := range m.ActionNodes {
		if !validNodeName(n.Name) || nodes[n.Name] {
			return fmt.Errorf("action node needs a unique valid name: %q", n.Name)
		}
		nodes[n.Name] = true
	}
	attachPath := map[string]string{}
	for _, a := range m.Attachments {
		attachPath[a.ID] = a.Path
	}
	seen := map[string]bool{}
	for _, e := range m.Routes {
		if seen[e.ID] {
			return fmt.Errorf("route %s is listed twice", e.ID)
		}
		seen[e.ID] = true
		if e.Path == "" {
			if e.Status != string(Invalid) || len(e.Gaps) == 0 {
				return fmt.Errorf("route %s has no attachment, so it must be invalid and say why", e.Origin)
			}
			continue
		}
		r, ok := routes[e.ID]
		if !ok || attachPath[e.ID] != e.Path {
			return fmt.Errorf("route %s has no route attachment at %s", e.Origin, e.Path)
		}
		if files[e.Source] != FileBetterGIRoute {
			return fmt.Errorf("route %s has no verbatim BetterGI file", e.Origin)
		}
		if e.Status != status(e.Gaps) {
			return fmt.Errorf("route %s status %s disagrees with its gaps", e.Origin, e.Status)
		}
		ids := map[string]bool{}
		for _, w := range r.Waypoints {
			ids[w.ID] = true
			if w.Action != "" && !nodes[w.Action] {
				return fmt.Errorf("route %s waypoint %s names action node %s, which the manifest does not list", e.Origin, w.ID, w.Action)
			}
		}
		for _, s := range e.Steps {
			for _, id := range append(append([]string{}, s.Waypoints...), s.Targets...) {
				if !ids[id] {
					return fmt.Errorf("route %s plan names unknown waypoint %s", e.Origin, id)
				}
			}
		}
	}
	for _, c := range m.Combat {
		if c.Path != "" && files[c.Path] != FileCombatMacro {
			return fmt.Errorf("combat strategy %s has no macro file at %s", c.Origin, c.Path)
		}
	}
	return nil
}

func checkFile(dir, rel, sum string) error {
	clean := path.Clean(rel)
	if rel == "" || clean != rel || path.IsAbs(clean) || strings.HasPrefix(clean, "..") || strings.Contains(rel, "\\") {
		return fmt.Errorf("pack path %q must be a clean relative slash path", rel)
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		return err
	}
	if recipe.Hash(data) != strings.ToLower(sum) {
		return fmt.Errorf("%s changed since the pack was written", rel)
	}
	return nil
}

func decodeStrict(p string, v any) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(v)
}
