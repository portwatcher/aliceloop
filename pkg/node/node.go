// Package node defines the small, stable set of AliceLoop node types a
// compiled pipeline uses beside Maa's own recognitions and actions. Each type
// is a Maa custom recognition or custom action with a JSON parameter object;
// this package holds the parameter types, their validation and the
// deterministic logic, with no dependency on the Maa binding, so it is fully
// testable without native libraries. pkg/maaext adapts it to Maa callbacks.
//
// Observations are never rebuilt here: a Reading names an ordinary Maa
// recognition node (OCR, TemplateMatch, FeatureMatch, ColorMatch, And, Or,
// NeuralNetwork*), and the adapter runs it on the frame being judged.
package node

import (
	"fmt"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/cond"
)

// Registered component names. Recognitions judge a frame; actions act.
const (
	Screen  = "AliceScreen"  // recognition: frame belongs to an expected catalog screen
	Compare = "AliceCompare" // recognition: strict numeric comparison on this frame
	Decide  = "AliceDecide"  // recognition: pick one eligible next candidate
	Heading = "AliceHeading" // recognition: the facing a HUD marker shows, in degrees
	Bearing = "AliceBearing" // recognition: direction, distance or turn between two boxes
	// State is AliceState: a condition on the run's estimated state
	// (pkg/state); its parameters live there, as pkg/state reads frames
	// through this package.
	State = "AliceState"
	// Absent is declared in absent.go: a recognition that hits when a node misses.

	Require     = "AliceRequire"     // action: input authorized on one fresh frame
	Snapshot    = "AliceSnapshot"    // action: capture exact decimals before spending
	VerifyDelta = "AliceVerifyDelta" // action: verify the exact change afterwards
	Navigate    = "AliceNavigate"    // action: closed-loop navigation leg
	Combat      = "AliceCombat"      // action: one fight, fought from the screen
	Resolve     = "AliceResolve"     // action: run the blocker resolver chain
)

// Recognitions and Actions list the component names by kind.
var (
	Recognitions = []string{Screen, Compare, Decide, Heading, Bearing, Absent, State}
	Actions      = []string{Require, Snapshot, VerifyDelta, Navigate, Combat, Resolve}
)

// Reading kinds.
const (
	KindText     = "text"     // joined OCR texts of the node's filtered results
	KindNumber   = "number"   // the same text, which must be one complete decimal
	KindPresence = "presence" // "present" when the node hits, otherwise empty
)

// Reading names one observation. Node is a recognition node of the same
// recipe; the value depends on Kind.
type Reading struct {
	Name string `json:"name"`
	Node string `json:"node"`
	Kind string `json:"kind"`
}

// Box is a result rectangle in captured pixels.
type Box struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	W    int    `json:"w"`
	H    int    `json:"h"`
	Text string `json:"text,omitempty"`
}

// Center is the box's center point.
func (b Box) Center() (int, int) { return b.X + b.W/2, b.Y + b.H/2 }

// Observation is what one recognition node returned on one frame. Boxes are
// the filtered results (for OCR: those matching expected), in reading order.
// Count is a color match's matched pixel count, read below its threshold
// too, so a watch item's min_rise can compare one frame with the last.
type Observation struct {
	Hit   bool  `json:"hit"`
	Boxes []Box `json:"boxes,omitempty"`
	Count int   `json:"count,omitempty"`
}

// Value is the reading's condition value for its kind.
func (o Observation) Value(kind string) string {
	if kind == KindPresence {
		if o.Hit {
			return "present"
		}
		return ""
	}
	if !o.Hit {
		return ""
	}
	texts := make([]string, 0, len(o.Boxes))
	for _, b := range ReadingOrder(o.Boxes) {
		if t := strings.TrimSpace(b.Text); t != "" {
			texts = append(texts, t)
		}
	}
	return strings.Join(texts, " ")
}

// ReadingOrder sorts boxes top to bottom, then left to right; boxes whose
// vertical centers lie within half a line are one row.
func ReadingOrder(boxes []Box) []Box {
	out := append([]Box(nil), boxes...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		ay, by := a.Y+a.H/2, b.Y+b.H/2
		line := max(a.H, b.H) / 2
		if ay-by > line || by-ay > line {
			return ay < by
		}
		return a.X < b.X
	})
	return out
}

// Observer runs one recognition node on the frame being judged. Every call
// made for one decision must use the same captured frame.
type Observer interface {
	Observe(node string) (Observation, error)
}

// Observed holds every reading of one frame.
type Observed struct {
	Values       map[string]string
	Observations map[string]Observation
}

// ObserveAll runs each reading once on the observer's frame.
func ObserveAll(readings []Reading, o Observer) (Observed, error) {
	out := Observed{Values: map[string]string{}, Observations: map[string]Observation{}}
	for _, r := range readings {
		obs, err := o.Observe(r.Node)
		if err != nil {
			return out, fmt.Errorf("reading %s (node %s): %w", r.Name, r.Node, err)
		}
		out.Observations[r.Name] = obs
		out.Values[r.Name] = obs.Value(r.Kind)
	}
	return out, nil
}

// validateReadings checks names, kinds and nodes, and returns the ROI table
// recipe conditions validate against: numbers are ocr_number (strict
// decimals), presence is a template signal, text is OCR text.
func validateReadings(readings []Reading) (map[string]cond.ROI, error) {
	if len(readings) == 0 || len(readings) > 16 {
		return nil, fmt.Errorf("1–16 readings are required")
	}
	rois := map[string]cond.ROI{}
	for _, r := range readings {
		if !validName(r.Name) || strings.TrimSpace(r.Node) == "" {
			return nil, fmt.Errorf("reading needs a name and a recognition node: %+v", r)
		}
		if _, dup := rois[r.Name]; dup {
			return nil, fmt.Errorf("duplicate reading %s", r.Name)
		}
		switch r.Kind {
		case KindText:
			rois[r.Name] = cond.ROI{Type: "ocr_text"}
		case KindNumber:
			rois[r.Name] = cond.ROI{Type: "ocr_number"}
		case KindPresence:
			rois[r.Name] = cond.ROI{Type: "template"}
		default:
			return nil, fmt.Errorf("reading %s has unknown kind %q", r.Name, r.Kind)
		}
	}
	return rois, nil
}

func validName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}
