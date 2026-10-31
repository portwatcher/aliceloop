package sim

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
)

// Perturbations disturb a simulated world the way a real client drifts
// from the recipe cooked on it: reworded labels, moved boxes, loading and
// popup frames, stale captures, another resolution, faint text, obstacles,
// slip and HUD dropouts. Every draw comes from the seed a world is built
// with: each perturbation hashes the seed with its own name, its stream,
// so adding one perturbation leaves the others' draws as they were. The
// same seed and the same sequence of captures and inputs give the same
// frames, labels and timings.
//
// Static perturbations (drift, remove, jitter, scale, render, obstacles)
// are drawn once when the world is built; dynamic ones (transitions,
// popups, latency, slip, dropouts) act on captures and inputs, each keyed
// by what it acts on (a page entered for the nth time, the nth capture,
// the nth move), not by wall time.
type Perturbations struct {
	Drift       *Drift       `json:"drift,omitempty"`
	Remove      *Remove      `json:"remove,omitempty"`
	Jitter      *Jitter      `json:"jitter,omitempty"`
	Transitions *Transitions `json:"transitions,omitempty"`
	Popups      *Popups      `json:"popups,omitempty"`
	Latency     *Latency     `json:"latency,omitempty"`
	Scale       *Scale       `json:"scale,omitempty"`
	Render      *Render      `json:"render,omitempty"`
	Obstacles   *Obstacles   `json:"obstacles,omitempty"`
	Slip        *Slip        `json:"slip,omitempty"`
	Dropouts    *Dropouts    `json:"dropouts,omitempty"`
}

// LabelRef names a label of the menu: its page and its text.
type LabelRef struct {
	Page string `json:"page"`
	Text string `json:"text"`
}

func (l LabelRef) String() string { return l.Page + "/" + l.Text }

// Drift rewords labels as a game update does (圣遗物推荐 → 圣遗物推荐·新):
// on each page, with probability Rate, one label drawn from the seed;
// Labels drift on every seed.
type Drift struct {
	Rate   float64    `json:"rate,omitempty"`
	Labels []LabelRef `json:"labels,omitempty"`
}

// Remove takes labels off their pages, for negative controls: a recipe
// that needs one must fail where it looks for it.
type Remove struct {
	Labels []LabelRef `json:"labels"`
}

// Jitter moves every label by up to PX pixels on each axis, drawn once.
type Jitter struct {
	PX int `json:"px"`
}

// Transitions shows Frames loading frames after every tap that changes
// the page (加载中, or an empty page with Blank); taps on them are lost.
type Transitions struct {
	Frames int  `json:"frames"`
	Blank  bool `json:"blank,omitempty"`
}

// Popups covers a page just entered with a dialog, with probability Rate
// per entry: 关闭 returns to the page, 确认 is a trap.
type Popups struct {
	Rate float64 `json:"rate"`
}

// Latency serves every rendered frame Frames more times before the world
// is drawn again: what an input changed shows up to Frames captures late.
type Latency struct {
	Frames int `json:"frames"`
}

// Scale renders the 640×360 client at Factor times its size, positions and
// boxes scaled (2 is 1280×720).
type Scale struct {
	Factor float64 `json:"factor"`
}

// Render makes text harder to read while PaddleOCR still reads it: another
// font size (the menu's is 20, the HUD's 22) and a contrast below 1.
type Render struct {
	FontSize float64 `json:"font_size,omitempty"`
	Contrast float64 `json:"contrast,omitempty"`
}

// Obstacles puts Count obstacles of Radius world units (default 1.5) on
// the patrol's path, in place of the one that appears after a few frames;
// walking into one blocks until a jump clears it.
type Obstacles struct {
	Count  int     `json:"count"`
	Radius float64 `json:"radius,omitempty"`
}

// Slip loses up to Max (a fraction) of every movement.
type Slip struct {
	Max float64 `json:"max"`
}

// Dropouts leaves the HUD's coordinates off a capture with probability
// Rate.
type Dropouts struct {
	Rate float64 `json:"rate"`
}

// World kinds.
const (
	WorldMenu   = "menu"
	WorldPatrol = "patrol"
)

// Validate refuses parameters out of range and perturbations the world
// does not have.
func (p Perturbations) Validate(world string) error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	unit := func(name string, v float64) {
		if v < 0 || v > 1 || math.IsNaN(v) {
			bad("%s must be within 0..1", name)
		}
	}
	only := func(name, w string, set bool) {
		if set && world != w {
			bad("%s applies to the %s world", name, w)
		}
	}
	only("drift", WorldMenu, p.Drift != nil)
	only("remove", WorldMenu, p.Remove != nil)
	only("jitter", WorldMenu, p.Jitter != nil)
	only("transitions", WorldMenu, p.Transitions != nil)
	only("popups", WorldMenu, p.Popups != nil)
	only("scale", WorldMenu, p.Scale != nil)
	only("obstacles", WorldPatrol, p.Obstacles != nil)
	only("slip", WorldPatrol, p.Slip != nil)
	only("dropouts", WorldPatrol, p.Dropouts != nil)
	if world != WorldMenu && world != WorldPatrol {
		bad("unknown world %q (menu or patrol)", world)
	}
	if d := p.Drift; d != nil {
		unit("drift.rate", d.Rate)
		if d.Rate == 0 && len(d.Labels) == 0 {
			bad("drift needs a rate or labels")
		}
	}
	if r := p.Remove; r != nil && len(r.Labels) == 0 {
		bad("remove needs labels")
	}
	if j := p.Jitter; j != nil && (j.PX < 1 || j.PX > 40) {
		bad("jitter.px must be within 1..40")
	}
	if t := p.Transitions; t != nil && (t.Frames < 1 || t.Frames > 30) {
		bad("transitions.frames must be within 1..30")
	}
	if pp := p.Popups; pp != nil {
		unit("popups.rate", pp.Rate)
	}
	if l := p.Latency; l != nil && (l.Frames < 1 || l.Frames > 10) {
		bad("latency.frames must be within 1..10")
	}
	if s := p.Scale; s != nil && (s.Factor < 0.5 || s.Factor > 3) {
		bad("scale.factor must be within 0.5..3")
	}
	if r := p.Render; r != nil {
		if r.FontSize != 0 && (r.FontSize < 8 || r.FontSize > 64) {
			bad("render.font_size must be within 8..64")
		}
		if r.Contrast != 0 && (r.Contrast < 0.1 || r.Contrast > 1) {
			bad("render.contrast must be within 0.1..1")
		}
	}
	if o := p.Obstacles; o != nil && (o.Count < 1 || o.Count > 8 || o.Radius < 0 || o.Radius > 4) {
		bad("obstacles.count must be within 1..8 and radius within 0..4")
	}
	if s := p.Slip; s != nil && (s.Max <= 0 || s.Max > 0.8) {
		bad("slip.max must be within 0..0.8")
	}
	if d := p.Dropouts; d != nil {
		unit("dropouts.rate", d.Rate)
	}
	return errors.Join(errs...)
}

// stream is a perturbation's own generator for draws made once.
func stream(seed uint64, name string) *rand.Rand {
	return rand.New(rand.NewPCG(seed, hash(name)))
}

// unit is a draw in [0, 1) keyed by the seed, a stream and what it acts
// on, independent of every other draw.
func unit(seed uint64, name string, keys ...any) float64 {
	h := fnv.New64a()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], seed)
	h.Write(b[:])
	fmt.Fprint(h, name)
	for _, k := range keys {
		fmt.Fprintf(h, "|%v", k)
	}
	return rand.New(rand.NewPCG(h.Sum64(), seed^0x9e3779b97f4a7c15)).Float64()
}

func hash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// sortedPages is the menu's pages in a fixed order, for draws made once.
func sortedPages(pages map[string][]MenuButton) []string {
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// driftVariant is a later version's wording of a label.
func driftVariant(text string, r *rand.Rand) string {
	if r.IntN(2) == 0 {
		return text + "·新"
	}
	return "新版" + text
}
