// Package combat fights one fight the way a player does: it keeps the
// selected target in front of the camera, closes in when it is out of
// reach, uses the skills that are ready in the order the recipe ranks them,
// drinks a potion when health runs low, and hands the actor back when no
// enemy is left. A human's rhythm comes from reacting to the screen (a
// skill comes off cooldown, the target moves), not from a fixed beat, so
// the fighter decides on what each frame shows: the target's name and
// overhead bar, its own health bar and each skill slot's icon.
//
// One goroutine captures and measures frames; another ticks every 10 ms,
// turns the camera smoothly (pkg/turn), holds the forward key and taps the
// skills, like pkg/follow's run.
package combat

import (
	"errors"
	"fmt"
	"image"
	"strings"
)

// Box is a rectangle [x, y, width, height] in the pixels of Spec.ClientSize.
type Box [4]int

// Color is an inclusive RGB range.
type Color struct {
	Lo [3]uint8 `json:"lo"`
	Hi [3]uint8 `json:"hi"`
}

func (c Color) has(r, g, b uint8) bool {
	return r >= c.Lo[0] && r <= c.Hi[0] && g >= c.Lo[1] && g <= c.Hi[1] && b >= c.Lo[2] && b <= c.Hi[2]
}

// validate refuses a range no pixel can be in (lo above hi in a channel)
// and one left unset (both ends black).
func (c Color) validate(what string) error {
	for i := range 3 {
		if c.Lo[i] > c.Hi[i] {
			return fmt.Errorf("combat: %s lo %v is above hi %v: no pixel is in it", what, c.Lo, c.Hi)
		}
	}
	if c.Hi == [3]uint8{} {
		return fmt.Errorf("combat: %s is not set (lo and hi both black)", what)
	}
	return nil
}

// Spec is the game's screen for fighting: where to read what a player
// reads, and the skills.
type Spec struct {
	// ClientSize is the client the boxes are measured in; frames of another
	// size scale them.
	ClientSize [2]int `json:"client_size"`
	// Name is where the selected target's name shows and NameColor its
	// colour for an enemy; at least NameMin such pixels mean an enemy is
	// selected.
	Name      Box   `json:"name"`
	NameColor Color `json:"name_color"`
	NameMin   int   `json:"name_min"`
	// Marker boxes are searched for the selected enemy's overhead bar
	// (MarkerColor, at least MarkerMin pixels), which the camera faces.
	Marker      []Box `json:"marker"`
	MarkerColor Color `json:"marker_color"`
	MarkerMin   int   `json:"marker_min"`
	// Ignore boxes are left out of the marker's search: the character's own
	// bar, the same colour, over its head at the screen's centre.
	Ignore []Box `json:"ignore,omitempty"`
	// HP is a thin box across the character's health bar, as wide as the
	// bar at full health; HPColor is its fill. The share of the box from the
	// first to the last filled column is the health left.
	HP      Box   `json:"hp"`
	HPColor Color `json:"hp_color"`
	// Skills in order of priority: the first one that may be used is.
	Skills []Skill `json:"skills"`
	// Danger zones are a fight's warnings on screen: an attack's marked
	// ground around the character, a boss's warning text; at least Min
	// pixels of Color in Box rolls the character aside.
	Danger []Zone `json:"danger,omitempty"`
}

// Zone is a box to watch for a colour.
type Zone struct {
	Box   Box    `json:"box"`
	Color Color  `json:"color"`
	Min   int    `json:"min"`
	Name  string `json:"name,omitempty"`
}

// Skill is one key the fighter presses.
type Skill struct {
	Name string `json:"name"`
	Key  string `json:"key"`
	// Slot is the skill's icon on the skill bar, ready while the icon's
	// mean brightness (0-255) is at least ReadyMin (a cooldown darkens it);
	// without ReadyMin the fighter learns the level from the skill's own
	// presses (skills.go). Without a slot the skill is always ready (a
	// basic attack, the mouse buttons).
	Slot     *Box    `json:"slot,omitempty"`
	ReadyMin float64 `json:"ready_min,omitempty"`
	// IntervalMS is the least time between two presses of this skill
	// (default 600): the game's own cooldown shows on the icon only a
	// moment after the press.
	IntervalMS int `json:"interval_ms,omitempty"`
	// HoldMS holds the key (default 60).
	HoldMS int `json:"hold_ms,omitempty"`
	// HPBelow uses it only while the health left is below this share (a
	// potion, a heal); 0 always.
	HPBelow float64 `json:"hp_below,omitempty"`
	// NoTarget uses it without a target in reach (a potion, a buff).
	NoTarget bool `json:"no_target,omitempty"`
	// After and WithinMS chain it: only within WithinMS after After was
	// pressed (the second hit of a combo).
	After    string `json:"after,omitempty"`
	WithinMS int    `json:"within_ms,omitempty"`
}

func (s Skill) interval() int {
	if s.IntervalMS > 0 {
		return s.IntervalMS
	}
	return 600
}

func (s Skill) hold() int {
	if s.HoldMS > 0 {
		return s.HoldMS
	}
	return 60
}

// Validate checks the spec against itself.
func (s Spec) Validate() error {
	if s.ClientSize[0] <= 0 || s.ClientSize[1] <= 0 {
		return errors.New("combat: client_size is the client the boxes are measured in")
	}
	in := func(b Box, what string) error {
		if b[2] <= 0 || b[3] <= 0 || b[0] < 0 || b[1] < 0 || b[0]+b[2] > s.ClientSize[0] || b[1]+b[3] > s.ClientSize[1] {
			return fmt.Errorf("combat: %s box %v is not inside the %dx%d client", what, b, s.ClientSize[0], s.ClientSize[1])
		}
		return nil
	}
	if err := in(s.Name, "name"); err != nil {
		return err
	}
	if err := in(s.HP, "hp"); err != nil {
		return err
	}
	if len(s.Marker) == 0 || s.NameMin <= 0 || s.MarkerMin <= 0 {
		return errors.New("combat: marker boxes, name_min and marker_min are required")
	}
	for _, c := range []struct {
		what string
		c    Color
	}{{"name_color", s.NameColor}, {"marker_color", s.MarkerColor}, {"hp_color", s.HPColor}} {
		if err := c.c.validate(c.what); err != nil {
			return err
		}
	}
	for _, b := range append(append([]Box(nil), s.Marker...), s.Ignore...) {
		if err := in(b, "marker or ignore"); err != nil {
			return err
		}
	}
	if len(s.Skills) == 0 {
		return errors.New("combat: no skills")
	}
	names := map[string]bool{}
	for _, k := range s.Skills {
		if k.Name == "" || strings.TrimSpace(k.Key) == "" || names[k.Name] {
			return fmt.Errorf("combat: skill %+v needs a unique name and a key", k)
		}
		names[k.Name] = true
		if k.Slot != nil {
			if err := in(*k.Slot, "skill "+k.Name+" slot"); err != nil {
				return err
			}
			if k.ReadyMin < 0 || k.ReadyMin > 255 {
				return fmt.Errorf("combat: skill %s: ready_min is the icon's brightness when ready, 0 (learned) to 255", k.Name)
			}
		}
		if k.HPBelow < 0 || k.HPBelow > 1 || k.IntervalMS < 0 || k.IntervalMS > 600000 || k.HoldMS < 0 || k.HoldMS > 5000 || k.WithinMS < 0 {
			return fmt.Errorf("combat: skill %s: hp_below 0-1, interval_ms 0-600000, hold_ms 0-5000", k.Name)
		}
	}
	for _, z := range s.Danger {
		if err := in(z.Box, "danger "+z.Name); err != nil {
			return err
		}
		if z.Min <= 0 {
			return fmt.Errorf("combat: danger zone %s needs min, the pixels that mean danger", z.Name)
		}
		if err := z.Color.validate("danger zone " + z.Name + " color"); err != nil {
			return err
		}
	}
	return s.validateChains()
}

// validateChains checks the combos: after names another skill, and
// following the chain ends at a skill pressed on its own; a skill after
// itself, or two after each other, could never be pressed.
func (s Spec) validateChains() error {
	after := map[string]string{}
	for _, k := range s.Skills {
		after[k.Name] = k.After
	}
	for _, k := range s.Skills {
		if k.After == "" {
			continue
		}
		if _, ok := after[k.After]; !ok || k.After == k.Name || k.WithinMS == 0 {
			return fmt.Errorf("combat: skill %s: after names another skill and needs within_ms", k.Name)
		}
		n := k.After
		for range s.Skills {
			if n = after[n]; n == "" {
				break
			}
		}
		if n != "" {
			return fmt.Errorf("combat: skill %s: its after chain goes round in a circle, so none of it is ever pressed", k.Name)
		}
	}
	return nil
}

// scale maps a box to a frame of size w x h.
func (s Spec) scale(b Box, w, h int) image.Rectangle {
	fx, fy := float64(w)/float64(s.ClientSize[0]), float64(h)/float64(s.ClientSize[1])
	r := image.Rect(int(float64(b[0])*fx), int(float64(b[1])*fy), int(float64(b[0]+b[2])*fx), int(float64(b[1]+b[3])*fy))
	return r.Intersect(image.Rect(0, 0, w, h))
}
