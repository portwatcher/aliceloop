package harness

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Measurements are the frame-space values the model measured on live
// frames, each with the evidence that measured it. Keys are canonical
// strings (rectKey, colorKey, the template path, sizeKey).
type Measurements struct {
	Rects     map[string]string `json:"rects"`
	Colors    map[string]string `json:"colors"`
	Templates map[string]string `json:"templates"`
	// TemplateDigests pins each cropped template's SHA-256.
	TemplateDigests map[string]string `json:"template_digests"`
	Sizes           map[string]string `json:"sizes"`
}

func newMeasurements() Measurements {
	var m Measurements
	m.init()
	return m
}

func (m *Measurements) init() {
	if m.Rects == nil {
		m.Rects = map[string]string{}
	}
	if m.Colors == nil {
		m.Colors = map[string]string{}
	}
	if m.Templates == nil {
		m.Templates = map[string]string{}
	}
	if m.TemplateDigests == nil {
		m.TemplateDigests = map[string]string{}
	}
	if m.Sizes == nil {
		m.Sizes = map[string]string{}
	}
}

func rectKey(r [4]int) string { return fmt.Sprintf("%d,%d,%d,%d", r[0], r[1], r[2], r[3]) }
func sizeKey(w, h int) string { return fmt.Sprintf("%dx%d", w, h) }
func colorKey(method int, lower, upper any) string {
	if method == 0 {
		method = 4
	}
	l, _ := json.Marshal(lower)
	u, _ := json.Marshal(upper)
	return fmt.Sprintf("%d|%s|%s", method, l, u)
}

// remember keeps the first evidence of a measured value.
func remember(m map[string]string, key, evidence string) {
	if _, ok := m[key]; !ok {
		m[key] = evidence
	}
}

// frameValue is one frame-space value of a recipe and the field that holds
// it, such as "Read.Gems/recognition.roi".
type frameValue struct {
	Field string
	kind  string // rect, color, template, size, corner
	key   string
	// digest is a template's content hash, checked against the crop.
	digest string
}

// frameValues lists the frame-space values of a node: its recognition's
// ROI, colour bounds and templates, AliceHeading's ROI and colours, its
// action's target and end rectangles, the square around AliceNavigate's
// minimap circle, and the minimap anchor's template and box corner.
func frameValues(n recipe.Node, digests map[string]string) []frameValue {
	var out []frameValue
	field := func(f string) string { return n.Name + "/" + f }
	r := n.Recognition
	if r.ROI != nil {
		out = append(out, frameValue{Field: field("recognition.roi"), kind: "rect", key: rectKey(*r.ROI)})
	}
	if r.Color != nil {
		out = append(out, frameValue{Field: field("recognition.color"), kind: "color", key: colorKey(r.Color.Method, r.Color.Lower, r.Color.Upper)})
	}
	if r.Image != nil {
		for _, t := range r.Image.Templates {
			out = append(out, frameValue{Field: field("recognition.image.templates"), kind: "template", key: t, digest: digests[t]})
		}
	}
	if h := r.Heading; h != nil {
		out = append(out, frameValue{Field: field("recognition.heading.roi"), kind: "rect", key: rectKey(h.ROI)},
			frameValue{Field: field("recognition.heading.color"), kind: "color", key: colorKey(4, [][3]int{h.Lower}, [][3]int{h.Upper})})
	}
	for name, t := range map[string]*recipe.Target{"action.target.rect": n.Action.Target, "action.end.rect": n.Action.End} {
		if t != nil && t.Rect != nil {
			out = append(out, frameValue{Field: field(name), kind: "rect", key: rectKey(*t.Rect)})
		}
	}
	if p := n.Action.Navigate; p != nil && p.Localizer.Minimap != nil {
		m := p.Localizer.Minimap
		c := m.Circle()
		out = append(out, frameValue{Field: field("action.navigate.localizer.minimap"), kind: "rect", key: rectKey([4]int{c.Min.X, c.Min.Y, c.Dx(), c.Dy()})})
		if m.Anchor != nil {
			corner := m.AnchorCorner()
			out = append(out, frameValue{Field: field("action.navigate.localizer.minimap.anchor.template"), kind: "template", key: m.Anchor.Template, digest: digests[m.Anchor.Template]},
				frameValue{Field: field("action.navigate.localizer.minimap.anchor"), kind: "corner", key: fmt.Sprintf("%d,%d", corner.X, corner.Y)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}

// templateDigests maps a template name (relative to image/) to the digest
// its attachment pins.
func templateDigests(r *recipe.Recipe) map[string]string {
	out := map[string]string{}
	for _, a := range r.Attachments {
		if a.Kind == recipe.KindImage {
			out[strings.TrimPrefix(a.Path, "image/")] = a.SHA256
		}
	}
	return out
}

// measured reports the evidence that measured v, or "".
func (m Measurements) measured(v frameValue) string {
	switch v.kind {
	case "rect":
		return m.Rects[v.key]
	case "color":
		return m.Colors[v.key]
	case "template":
		if m.TemplateDigests[v.key] != "" && m.TemplateDigests[v.key] == v.digest {
			return m.Templates[v.key]
		}
	case "size":
		return m.Sizes[v.key]
	case "corner":
		// The anchor's box (centre − offset) is where a measured box
		// starts: the anchor's crop or a template_match hit of it.
		var found []string
		for k, ev := range m.Rects {
			if strings.HasPrefix(k, v.key+",") {
				found = append(found, ev)
			}
		}
		sort.Strings(found)
		if len(found) > 0 {
			return found[0]
		}
	}
	return ""
}

// unmeasured lists the frame-space values of the nodes of next that are new
// or changed against prev (and client_size when it changed) that no live
// measurement supports.
func unmeasured(prev, next *recipe.Recipe, m Measurements) []frameValue {
	old := map[string]string{}
	if prev != nil {
		for _, n := range prev.Nodes {
			old[n.Name] = digestOf(n)
		}
	}
	digests := templateDigests(next)
	var out []frameValue
	for _, n := range next.Nodes {
		if old[n.Name] == digestOf(n) {
			continue
		}
		for _, v := range frameValues(n, digests) {
			if m.measured(v) == "" {
				out = append(out, v)
			}
		}
	}
	if len(next.ClientSize) == 2 && (prev == nil || !equalInts(prev.ClientSize, next.ClientSize)) {
		v := frameValue{Field: "client_size", kind: "size", key: sizeKey(next.ClientSize[0], next.ClientSize[1])}
		if m.measured(v) == "" {
			out = append(out, v)
		}
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
