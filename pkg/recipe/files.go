package recipe

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // world maps may be JPEG
	_ "image/png"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/node"
)

// Attachment kinds: per-game data a recipe may carry. There is no kind for
// recorded input; routes are coordinates, not keystroke timings.
const (
	KindImage       = "image"        // a template under image/ (icons, labels, markers)
	KindWorldMap    = "world_map"    // a world map image for map/minimap localization
	KindMapFeatures = "map_features" // precomputed features of a world map
	KindRoute       = "route"        // a node.Route JSON file
	KindMapFrame    = "map_frame"    // a node.MapFrame JSON file: route coordinates on a world map
	KindKeyBindings = "key_bindings" // the game's key bindings as JSON {name: code}
)

// AttachmentKinds are the kinds validation accepts.
var AttachmentKinds = []string{KindImage, KindWorldMap, KindMapFeatures, KindRoute, KindMapFrame, KindKeyBindings}

// Attachment is one file inside the recipe directory. SHA256 pins the
// content the recipe was validated with; Load refuses a changed file.
type Attachment struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	// Source says where the data came from (a wiki, a capture session, a
	// BetterGI route export), for repair and review.
	Source string `json:"source,omitempty"`
}

func (b Recipe) validateAttachments() (map[string]Attachment, error) {
	out := map[string]Attachment{}
	for _, a := range b.Attachments {
		if !nodeName.MatchString(a.ID) || out[a.ID].ID != "" {
			return nil, fmt.Errorf("attachment needs a unique id: %+v", a)
		}
		if !slices.Contains(AttachmentKinds, a.Kind) {
			return nil, fmt.Errorf("attachment %s has unsupported kind %q", a.ID, a.Kind)
		}
		clean := path.Clean(a.Path)
		if a.Path == "" || clean != a.Path || path.IsAbs(clean) || strings.HasPrefix(clean, "..") || strings.Contains(a.Path, "\\") {
			return nil, fmt.Errorf("attachment %s path must be a clean relative slash path", a.ID)
		}
		if a.Kind == KindImage && !strings.HasPrefix(clean, "image/") {
			return nil, fmt.Errorf("image attachment %s must live under image/", a.ID)
		}
		if len(a.SHA256) != 64 {
			return nil, fmt.Errorf("attachment %s needs a sha256", a.ID)
		}
		out[a.ID] = a
	}
	return out, nil
}

// Hash returns the hex SHA-256 of data, for Attachment.SHA256.
func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ManifestFile is the recipe's own file at the directory root.
const ManifestFile = "recipe.json"

// Write stores the recipe in dir as a Maa resource directory: recipe.json
// and pipeline/<name>.json. Attachment files must already be in dir.
func (b Recipe) Write(dir string) error {
	pipeline, err := b.MaaPipeline()
	if err != nil {
		return err
	}
	if err := b.verifyFiles(dir); err != nil {
		return err
	}
	manifest, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "pipeline"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "pipeline", b.Name+".json"), append(pipeline, '\n'), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ManifestFile), append(manifest, '\n'), 0o644)
}

// Load reads dir/recipe.json strictly, validates it, and checks every
// attachment's hash and the generated pipeline against the stored one.
func Load(dir string) (*Loaded, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, err
	}
	var b Recipe
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	if err := b.verifyFiles(dir); err != nil {
		return nil, err
	}
	want, err := b.MaaPipeline()
	if err != nil {
		return nil, err
	}
	have, err := os.ReadFile(filepath.Join(dir, "pipeline", b.Name+".json"))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(bytes.TrimSpace(have), bytes.TrimSpace(want)) {
		return nil, fmt.Errorf("pipeline/%s.json was edited by hand; regenerate it from %s", b.Name, ManifestFile)
	}
	l := &Loaded{Recipe: b, Dir: dir, routes: map[string]node.Route{}, frames: map[string]node.MapFrame{}, maps: &worldMaps{byID: map[string]*image.RGBA{}}}
	kinds := map[string]string{}
	for _, a := range b.Attachments {
		kinds[a.ID] = a.Kind
	}
	for _, a := range b.Attachments {
		switch a.Kind {
		case KindRoute:
			var r node.Route
			if err := decodeFile(dir, a, &r); err != nil {
				return nil, err
			}
			if err := r.Validate(); err != nil {
				return nil, err
			}
			if r.ID != a.ID {
				return nil, fmt.Errorf("route file %s declares id %s", a.ID, r.ID)
			}
			if r.Frame != "" && kinds[r.Frame] != KindMapFrame {
				return nil, fmt.Errorf("route %s names %q, which is not a map_frame attachment", r.ID, r.Frame)
			}
			l.routes[a.ID] = r
		case KindMapFrame:
			var f node.MapFrame
			if err := decodeFile(dir, a, &f); err != nil {
				return nil, err
			}
			if err := f.Validate(); err != nil {
				return nil, err
			}
			if f.ID != a.ID || kinds[f.Image] != KindWorldMap {
				return nil, fmt.Errorf("map frame %s must declare its own id and a world_map image", a.ID)
			}
			l.frames[a.ID] = f
		}
	}
	if err := l.checkMinimapRoutes(); err != nil {
		return nil, err
	}
	return l, nil
}

// checkMinimapRoutes requires the route of a minimap leg to be drawn in the
// localizer's map frame, whose fixes are in that frame's coordinates.
func (l *Loaded) checkMinimapRoutes() error {
	for _, n := range l.Nodes {
		p := n.Action.Navigate
		if p == nil || p.Localizer.Minimap == nil {
			continue
		}
		if r := l.routes[p.Target.Route]; r.Frame != p.Localizer.Minimap.Frame {
			return fmt.Errorf("node %s: route %s is in frame %q, but its minimap localizes in %q", n.Name, r.ID, r.Frame, p.Localizer.Minimap.Frame)
		}
	}
	return nil
}

func decodeFile(dir string, a Attachment, v any) error {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(a.Path)))
	if err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s %s: %w", a.Kind, a.ID, err)
	}
	return nil
}

func (b Recipe) verifyFiles(dir string) error {
	for _, a := range b.Attachments {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(a.Path)))
		if err != nil {
			return fmt.Errorf("attachment %s: %w", a.ID, err)
		}
		if Hash(data) != strings.ToLower(a.SHA256) {
			return fmt.Errorf("attachment %s changed since the recipe was compiled", a.ID)
		}
	}
	return nil
}

// Loaded is a verified recipe on disk. It supplies AliceNavigate's routes,
// map frames and world maps.
type Loaded struct {
	Recipe
	Dir     string
	routes  map[string]node.Route
	frames  map[string]node.MapFrame
	android bool

	// maps caches decoded world maps; copies of a Loaded share it.
	maps *worldMaps
}

type worldMaps struct {
	mu   sync.Mutex
	byID map[string]*image.RGBA
}

// SetAndroid selects Android key codes for steering.
func (l *Loaded) SetAndroid(v bool) { l.android = v }

func (l *Loaded) Android() bool { return l.android }

// MapFrame returns a verified map frame attachment.
func (l *Loaded) MapFrame(id string) (node.MapFrame, error) {
	f, ok := l.frames[id]
	if !ok {
		return node.MapFrame{}, fmt.Errorf("recipe has no map frame %s", id)
	}
	return f, nil
}

// Route returns a verified route attachment.
func (l *Loaded) Route(id string) (node.Route, error) {
	r, ok := l.routes[id]
	if !ok {
		return node.Route{}, fmt.Errorf("recipe has no route %s", id)
	}
	return r, nil
}

// MaxWorldMapSide bounds a decoded world map (4 bytes a pixel, 1 GiB at the
// limit); relocalizing over the whole map grows with its area as well.
const MaxWorldMapSide = 16384

// WorldMap decodes a world_map attachment (PNG or JPEG) on first use and
// keeps it for the life of the recipe Load returned, so a session decodes
// each map once. The file must still have the digest the recipe was loaded
// with.
func (l *Loaded) WorldMap(id string) (image.Image, error) {
	if l.maps == nil {
		return l.decodeWorldMap(id)
	}
	l.maps.mu.Lock()
	defer l.maps.mu.Unlock()
	if m, ok := l.maps.byID[id]; ok {
		return m, nil
	}
	m, err := l.decodeWorldMap(id)
	if err != nil {
		return nil, err
	}
	l.maps.byID[id] = m
	return m, nil
}

func (l *Loaded) decodeWorldMap(id string) (*image.RGBA, error) {
	var a *Attachment
	for i := range l.Attachments {
		if l.Attachments[i].ID == id && l.Attachments[i].Kind == KindWorldMap {
			a = &l.Attachments[i]
		}
	}
	if a == nil {
		return nil, fmt.Errorf("recipe has no world map %s", id)
	}
	data, err := os.ReadFile(filepath.Join(l.Dir, filepath.FromSlash(a.Path)))
	if err != nil {
		return nil, fmt.Errorf("world map %s: %w", id, err)
	}
	if Hash(data) != strings.ToLower(a.SHA256) {
		return nil, fmt.Errorf("attachment %s changed since the recipe was compiled", id)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("world map %s: %w", id, err)
	}
	if cfg.Width > MaxWorldMapSide || cfg.Height > MaxWorldMapSide {
		return nil, fmt.Errorf("world map %s is %dx%d; at most %d px a side, the region the recipe walks", id, cfg.Width, cfg.Height, MaxWorldMapSide)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("world map %s: %w", id, err)
	}
	// One RGBA copy keeps every block copy of a fix on draw's fast path.
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba.Bounds().Min != (image.Point{}) {
		rgba = image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	return rgba, nil
}
