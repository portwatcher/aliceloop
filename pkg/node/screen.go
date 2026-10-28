package node

import (
	"fmt"
	"slices"
)

// Screen states besides catalog names. Unknown is a real state a pipeline
// may expect (and hand to the resolver chain); ambiguous never matches.
const (
	ScreenUnknown   = "unknown"
	ScreenAmbiguous = "ambiguous"
)

// Catalog is a game's named screens, part of its per-game data. Each
// signature is a recognition node of the recipe (usually an And of OCR and
// TemplateMatch, all positive evidence) that hits only on that screen.
type Catalog struct {
	Screens []ScreenDef `json:"screens"`
}

// ScreenDef names one screen and the recognition node that proves it.
type ScreenDef struct {
	Name      string `json:"name"`
	Signature string `json:"signature"`
}

func (c Catalog) Validate() error {
	if len(c.Screens) == 0 || len(c.Screens) > 256 {
		return fmt.Errorf("screen catalog needs 1–256 screens")
	}
	seen := map[string]bool{}
	for _, s := range c.Screens {
		if !validName(s.Name) || s.Signature == "" {
			return fmt.Errorf("screen needs a name and a signature node: %+v", s)
		}
		if s.Name == ScreenUnknown || s.Name == ScreenAmbiguous {
			return fmt.Errorf("screen name %s is reserved", s.Name)
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate screen %s", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

// Has reports whether name is a catalog screen.
func (c Catalog) Has(name string) bool {
	for _, s := range c.Screens {
		if s.Name == name {
			return true
		}
	}
	return false
}

// Classification is one frame's screen: a catalog name, unknown when no
// signature hit, or ambiguous when several did.
type Classification struct {
	Screen  string   `json:"screen"`
	Matched []string `json:"matched,omitempty"`
}

// Classify runs every signature on one frame. The rule is exact: one hit
// names the screen, none is unknown, several are ambiguous.
func (c Catalog) Classify(o Observer) (Classification, error) {
	if err := c.Validate(); err != nil {
		return Classification{}, err
	}
	var matched []string
	for _, s := range c.Screens {
		obs, err := o.Observe(s.Signature)
		if err != nil {
			return Classification{}, fmt.Errorf("screen %s: %w", s.Name, err)
		}
		if obs.Hit {
			matched = append(matched, s.Name)
		}
	}
	switch len(matched) {
	case 0:
		return Classification{Screen: ScreenUnknown}, nil
	case 1:
		return Classification{Screen: matched[0], Matched: matched}, nil
	}
	return Classification{Screen: ScreenAmbiguous, Matched: matched}, nil
}

// ScreenParams is AliceScreen: a recognition that hits when the frame is
// one of Expect.
//
//	{"expect": ["source"]}      {"expect": ["unknown"]}
type ScreenParams struct {
	Expect []string `json:"expect"`
}

func (p ScreenParams) Validate(c Catalog) error {
	if len(p.Expect) == 0 {
		return fmt.Errorf("%s needs expected screens", Screen)
	}
	for _, e := range p.Expect {
		if e == ScreenAmbiguous || e != ScreenUnknown && !c.Has(e) {
			return fmt.Errorf("%s expects unknown screen name %q", Screen, e)
		}
	}
	return nil
}

// Hit classifies the frame and reports whether it is expected.
func (p ScreenParams) Hit(c Catalog, o Observer) (bool, Classification, error) {
	if err := p.Validate(c); err != nil {
		return false, Classification{}, err
	}
	got, err := c.Classify(o)
	if err != nil {
		return false, got, err
	}
	return slices.Contains(p.Expect, got.Screen), got, nil
}
