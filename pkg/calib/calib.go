// Package calib keeps what one machine measured about one game's controls:
// how many mouse pixels turn the camera a degree, whether the pitch is
// inverted, the camera's field of view and how far it hangs behind the
// character in each route map. These belong to the machine and the
// player's settings (mouse DPI, in-game sensitivity, zoom), not to a
// recipe: a recipe written on one machine carries that machine's numbers,
// which are wrong on another. A run loads the profile of its recipe's game
// and its values take the place of the recipe's (node.NavigateParams and
// node.CombatParams Calibrate); `aliceloop calibrate --save GAME` writes
// it.
//
// The profile is ~/.aliceloop/calibration/<game>.json.
package calib

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/portwatcher/aliceloop/pkg/config"
)

// Profile is one game's calibration on this machine. A zero field is not
// known and leaves the recipe's value.
type Profile struct {
	Game string `json:"game"`
	// YawPxPerDegree and PitchPxPerDegree are the relative mouse pixels
	// that turn the camera one degree; InvertPitch says a positive dy looks
	// up.
	YawPxPerDegree   float64 `json:"yaw_px_per_degree,omitempty"`
	PitchPxPerDegree float64 `json:"pitch_px_per_degree,omitempty"`
	InvertPitch      bool    `json:"invert_pitch,omitempty"`
	// HFOVDeg is the game camera's horizontal field of view.
	HFOVDeg float64 `json:"hfov_deg,omitempty"`
	// CameraArm is how far behind the character the camera hangs, by route
	// map, in that map's units (a map's units are its own).
	CameraArm map[string]float64 `json:"camera_arm,omitempty"`
	// Updated is when the profile was last written; Notes says how each
	// value was measured.
	Updated time.Time         `json:"updated"`
	Notes   map[string]string `json:"notes,omitempty"`
}

// GameID is what a recipe's game id looks like (recipe.Game.ID).
var GameID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Dir is ~/.aliceloop/calibration.
func Dir() string { return filepath.Join(config.HomeDir(), "calibration") }

// Path is the profile file of game under dir (Dir when empty).
func Path(dir, game string) (string, error) {
	if !GameID.MatchString(game) {
		return "", fmt.Errorf("calib: %q is not a game id", game)
	}
	if dir == "" {
		dir = Dir()
	}
	return filepath.Join(dir, game+".json"), nil
}

// Load reads game's profile under dir (Dir when empty); ok is false when
// the machine has none.
func Load(dir, game string) (p Profile, ok bool, err error) {
	path, err := Path(dir, game)
	if err != nil {
		return Profile{}, false, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Profile{Game: game}, false, nil
	}
	if err != nil {
		return Profile{}, false, err
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return Profile{}, false, fmt.Errorf("%s: %w", path, err)
	}
	if p.Game == "" {
		p.Game = game
	}
	if p.Game != game {
		return Profile{}, false, fmt.Errorf("%s is the profile of %q, not %q", path, p.Game, game)
	}
	if err := p.Validate(); err != nil {
		return Profile{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return p, true, nil
}

// Save writes the profile under dir (Dir when empty), atomically.
func Save(dir string, p Profile) (string, error) {
	if err := p.Validate(); err != nil {
		return "", err
	}
	path, err := Path(dir, p.Game)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	p.Updated = time.Now()
	raw, err := json.MarshalIndent(p, "", " ")
	if err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// Validate checks the values are ones a measurement can give.
func (p Profile) Validate() error {
	if !GameID.MatchString(p.Game) {
		return fmt.Errorf("calib: %q is not a game id", p.Game)
	}
	gain := func(v float64) bool { return v == 0 || v > 0.05 && v < 1000 }
	if !gain(p.YawPxPerDegree) || !gain(p.PitchPxPerDegree) {
		return errors.New("calib: the mouse gains must be 0 (unknown) or 0.05–1000 pixels a degree")
	}
	if p.HFOVDeg != 0 && (p.HFOVDeg < 20 || p.HFOVDeg > 150) || math.IsNaN(p.HFOVDeg) {
		return errors.New("calib: hfov_deg must be 0 (unknown) or 20–150")
	}
	for m, a := range p.CameraArm {
		if !(a > 0 && a < 1000) {
			return fmt.Errorf("calib: the camera arm in map %s must be above 0", m)
		}
	}
	return nil
}

// Note records how a value was measured.
func (p *Profile) Note(field, how string) {
	if p.Notes == nil {
		p.Notes = map[string]string{}
	}
	p.Notes[field] = how
}

// Arm is the camera's arm measured in route map name, or 0.
func (p Profile) Arm(name string) float64 { return p.CameraArm[name] }
