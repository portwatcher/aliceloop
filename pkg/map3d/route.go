package map3d

import (
	"encoding/json"
	"fmt"
	"math"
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
	// Character is where the video's character stood at this keyframe
	// (loc/characters.json, written by the map's export stage when its
	// description has an actor box), when known.
	Character    [3]float64
	HasCharacter bool
}

// Build is the build id map.json records: a hash of what the map was
// exported from, the same for an identical rebuild (tools/routemap's
// export stage). A map exported before 2026-11-11 has none: "".
func Build(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "map.json"))
	if err != nil {
		return "", err
	}
	var m struct {
		Build string `json:"build"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", fmt.Errorf("%s/map.json: %w", dir, err)
	}
	return m.Build, nil
}

// BuildID is what a map's build id looks like.
var BuildID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// CheckBuild refuses a map whose build is not want: a leg written for one
// build of a map (its blind stretches, events and route seconds come from
// that build's check) may not fit another. An empty want checks nothing.
func CheckBuild(dir, want string) error {
	if want == "" {
		return nil
	}
	got, err := Build(dir)
	if err != nil {
		return err
	}
	if got != want {
		have := "no build id (exported before 2026-11-11)"
		if got != "" {
			have = "build " + got
		}
		return fmt.Errorf("map3d: %s has %s, but the leg was written for build %s: regenerate the legs from the map's follow.json "+
			"(tools/routemap/pipeline.py, stage follow) or, after checking its blind stretches and events, set map_build to the map's build", dir, have, want)
	}
	return nil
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
	return out, addCharacters(dir, out)
}

// addCharacters fills in the video character's positions when the map has
// them, matched to the route by time.
func addCharacters(dir string, poses []RoutePose) error {
	raw, err := os.ReadFile(filepath.Join(dir, "loc", "characters.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var c struct {
		Character [][]float64 `json:"character"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return fmt.Errorf("%s/loc/characters.json: %w", dir, err)
	}
	at := map[int64][3]float64{}
	for _, r := range c.Character {
		if len(r) == 4 {
			at[int64(math.Round(r[0]*100))] = [3]float64{r[1], r[2], r[3]}
		}
	}
	for i := range poses {
		if p, ok := at[int64(math.Round(poses[i].T*100))]; ok {
			poses[i].Character, poses[i].HasCharacter = p, true
		}
	}
	return nil
}
