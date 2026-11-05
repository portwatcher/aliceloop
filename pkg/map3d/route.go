package map3d

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// MapName is a route map directory's name under the maps root.
var MapName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)

// MapsRoot is ~/.aliceloop/maps.
func MapsRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".aliceloop", "maps")
	}
	return filepath.Join(home, ".aliceloop", "maps")
}

// Dir is the directory of map name under root (MapsRoot when empty).
func Dir(root, name string) (string, error) {
	if !MapName.MatchString(name) {
		return "", fmt.Errorf("map3d: invalid map name %q", name)
	}
	if root == "" {
		root = MapsRoot()
	}
	return filepath.Join(root, name), nil
}

// RoutePose is one keyframe of the map's reference route: the source
// video's time, the camera centre and its forward axis in the map's frame,
// and the route segment.
type RoutePose struct {
	T        float64
	Position [3]float64
	Forward  [3]float64
	Segment  int
}

// LoadRoute reads map.json's route, ordered by time.
func LoadRoute(dir string) ([]RoutePose, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "map.json"))
	if err != nil {
		return nil, err
	}
	var m struct {
		Route [][]float64 `json:"route"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("%s/map.json: %w", dir, err)
	}
	out := make([]RoutePose, 0, len(m.Route))
	for i, r := range m.Route {
		if len(r) < 8 {
			return nil, fmt.Errorf("%s/map.json: route row %d has %d values, want 8", dir, i, len(r))
		}
		out = append(out, RoutePose{T: r[0], Position: [3]float64{r[1], r[2], r[3]}, Forward: [3]float64{r[4], r[5], r[6]}, Segment: int(r[7])})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s/map.json has no route", dir)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T < out[j].T })
	return out, nil
}
