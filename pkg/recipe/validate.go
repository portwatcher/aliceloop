package recipe

import (
	"fmt"
	"image"
	"maps"
	"regexp"
	"slices"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/classifier"
	"github.com/portwatcher/aliceloop/pkg/node"
)

func (b Recipe) validateNode(n *Node, idx map[string]*Node, attachments map[string]Attachment) error {
	ref := func(what, name string) error {
		if idx[name] == nil {
			return fmt.Errorf("%s refers to undefined node %q", what, name)
		}
		return nil
	}
	for _, list := range [][]Ref{n.Next, n.OnError} {
		if len(list) > 64 {
			return fmt.Errorf("a next/on_error list has more than 64 entries")
		}
		for _, r := range list {
			if r.Anchor {
				continue
			}
			if err := ref("next/on_error", r.Node); err != nil {
				return err
			}
		}
	}
	for name, v := range map[string]*int{"timeout_ms": n.TimeoutMS, "rate_limit_ms": n.RateLimitMS, "pre_delay_ms": n.PreDelayMS, "post_delay_ms": n.PostDelayMS, "max_hit": n.MaxHit} {
		if v != nil && (*v < 0 || *v > 3600000) {
			return fmt.Errorf("%s must be 0–3600000", name)
		}
	}
	if err := b.validateRecognition(n.Recognition, ref); err != nil {
		return err
	}
	// an input on nothing read: a value only an empty reading gives
	// authorizes no action (docs/state-review.md §5)
	if n.Recognition.Type == node.State && n.Recognition.State != nil && b.State != nil && n.Action.Type != DoNothing {
		if err := n.Recognition.State.When.CheckEmptyOnly(*b.State); err != nil {
			return err
		}
	}
	if err := b.validateAction(n, ref, attachments); err != nil {
		return err
	}
	return b.checkAvoid(n, idx)
}

func readingRefs(rs []node.Reading, ref func(string, string) error) error {
	for _, r := range rs {
		if err := ref("reading "+r.Name, r.Node); err != nil {
			return err
		}
	}
	return nil
}

// macroRefs checks the recognition nodes an observed macro names: its
// watch items and its until and aim steps.
func macroRefs(p node.RequireParams, ref func(string, string) error) error {
	for _, w := range p.Watch {
		if err := ref("watch", w.Node); err != nil {
			return err
		}
	}
	for i, s := range p.Macro {
		if s.Until != "" {
			if err := ref(fmt.Sprintf("macro step %d until", i+1), s.Until); err != nil {
				return err
			}
		}
		if s.Aim != "" {
			if err := ref(fmt.Sprintf("macro step %d aim", i+1), s.Aim); err != nil {
				return err
			}
		}
	}
	return nil
}

// only reports whether exactly the named parameter block is present.
func only(want string, blocks map[string]bool) error {
	for name, present := range blocks {
		if present != (name == want) {
			if present {
				return fmt.Errorf("unexpected %s parameters", name)
			}
			return fmt.Errorf("missing %s parameters", name)
		}
	}
	return nil
}

// recognitionBlocks and actionBlocks are every type the validator accepts,
// Maa's and AliceLoop's (node.Recognitions, node.Actions), with the one
// parameter block each needs ("" for none).
var (
	recognitionBlocks = map[string]string{DirectHit: "", OCR: "ocr", TemplateMatch: "image", FeatureMatch: "image", ColorMatch: "color", NeuralNetworkClassify: "classify", And: "all_of", Or: "any_of",
		node.Screen: "screen", node.Compare: "compare", node.Decide: "decide", node.Heading: "heading", node.Bearing: "bearing", node.Absent: "absent", node.State: "state"}
	actionBlocks = map[string]string{DoNothing: "", Click: "", LongPress: "", Swipe: "", Scroll: "", ClickKey: "", LongPressKey: "", KeyDown: "", KeyUp: "", InputText: "", StopTask: "",
		node.Require: "require", node.Snapshot: "snapshot", node.VerifyDelta: "verify_delta", node.Navigate: "navigate", node.Combat: "combat", node.Resolve: "resolve"}
)

// RecognitionTypes lists the recognition types a recipe may use, sorted.
func RecognitionTypes() []string { return slices.Sorted(maps.Keys(recognitionBlocks)) }

// ActionTypes lists the action types a recipe may use, sorted.
func ActionTypes() []string { return slices.Sorted(maps.Keys(actionBlocks)) }

func (b Recipe) validateRecognition(r Recognition, ref func(string, string) error) error {
	blocks := map[string]bool{"ocr": r.OCR != nil, "image": r.Image != nil, "color": r.Color != nil, "classify": r.Classify != nil, "all_of": len(r.AllOf) > 0, "any_of": len(r.AnyOf) > 0,
		"screen": r.Screen != nil, "compare": r.Compare != nil, "decide": r.Decide != nil, "heading": r.Heading != nil, "bearing": r.Bearing != nil, "absent": r.Absent != nil, "state": r.State != nil}
	block, ok := recognitionBlocks[r.Type]
	if !ok {
		return fmt.Errorf("unknown recognition type %q", r.Type)
	}
	if err := only(block, blocks); err != nil {
		return fmt.Errorf("recognition %s: %w", r.Type, err)
	}
	if r.ROI != nil && (r.ROI[2] < 0 || r.ROI[3] < 0) {
		return fmt.Errorf("roi width and height must be nonnegative")
	}
	switch r.Type {
	case OCR:
		for _, e := range r.OCR.Expected {
			if _, err := regexp.Compile(e); err != nil {
				return fmt.Errorf("OCR expected %q: %w", e, err)
			}
		}
		if r.OCR.ColorFilter != "" {
			if err := ref("OCR color_filter", r.OCR.ColorFilter); err != nil {
				return err
			}
		}
	case TemplateMatch, FeatureMatch:
		if len(r.Image.Templates) == 0 {
			return fmt.Errorf("%s needs templates", r.Type)
		}
	case NeuralNetworkClassify:
		_, err := r.Classify.indices()
		return err
	case And, Or:
		for _, name := range append(append([]string(nil), r.AllOf...), r.AnyOf...) {
			if err := ref(r.Type, name); err != nil {
				return err
			}
		}
	case node.Screen:
		return r.Screen.Validate(b.Catalog())
	case node.State:
		if b.State == nil {
			return fmt.Errorf("%s needs the recipe's state block", node.State)
		}
		return r.State.When.Validate(*b.State)
	case node.Absent:
		if err := r.Absent.Validate(); err != nil {
			return err
		}
		return ref("absent", r.Absent.Node)
	case node.Heading:
		return r.Heading.Validate()
	case node.Bearing:
		if err := r.Bearing.Validate(); err != nil {
			return err
		}
		for _, name := range r.Bearing.Nodes() {
			if err := ref("bearing", name); err != nil {
				return err
			}
		}
	case node.Compare:
		if err := r.Compare.Validate(); err != nil {
			return err
		}
		refs := []node.Reading{r.Compare.Left}
		if r.Compare.Right != nil {
			refs = append(refs, *r.Compare.Right)
		}
		return readingRefs(refs, ref)
	case node.Decide:
		if err := r.Decide.Validate(); err != nil {
			return err
		}
		for _, c := range r.Decide.Candidates {
			if err := ref("decide candidate", c.Node); err != nil {
				return err
			}
		}
	}
	return nil
}

// labels are the model's class names: the block's own, else the
// installable model's (pkg/classifier).
func (c ClassifyParams) labels() ([]string, error) {
	if !classifier.ValidName(c.Model) {
		return nil, fmt.Errorf("classify model %q must be a name of lowercase letters, digits, _ and - (the model file is NAME.onnx)", c.Model)
	}
	if len(c.Labels) > 0 {
		return c.Labels, nil
	}
	m, ok := classifier.Lookup(c.Model)
	if !ok {
		return nil, fmt.Errorf("classify model %q is not one AliceLoop installs: give its labels", c.Model)
	}
	return m.Labels, nil
}

// indices are the expected labels' class indices, in the block's order.
func (c ClassifyParams) indices() ([]int, error) {
	labels, err := c.labels()
	if err != nil {
		return nil, err
	}
	if len(labels) > 1000 {
		return nil, fmt.Errorf("classify labels: at most 1000")
	}
	for i, l := range labels {
		if l == "" || slices.Index(labels, l) != i {
			return nil, fmt.Errorf("classify labels must be distinct and not blank")
		}
	}
	if len(c.Expected) == 0 {
		return nil, fmt.Errorf("classify needs expected labels (%v)", labels)
	}
	out := make([]int, 0, len(c.Expected))
	for _, e := range c.Expected {
		i := slices.Index(labels, e)
		if i < 0 {
			return nil, fmt.Errorf("classify expected %q is not a label of %s (%v)", e, c.Model, labels)
		}
		if slices.Contains(out, i) {
			return nil, fmt.Errorf("classify expected %q twice", e)
		}
		out = append(out, i)
	}
	return out, nil
}

// ClassifierModels are the classifier models the recipe's classify nodes
// name, sorted: what a run needs installed beside the runtime.
func (b Recipe) ClassifierModels() []string {
	var out []string
	for _, n := range b.Nodes {
		if c := n.Recognition.Classify; c != nil && !slices.Contains(out, c.Model) {
			out = append(out, c.Model)
		}
	}
	sort.Strings(out)
	return out
}

func (b Recipe) validateAction(n *Node, ref func(string, string) error, attachments map[string]Attachment) error {
	a := n.Action
	blocks := map[string]bool{"require": a.Require != nil, "snapshot": a.Snapshot != nil, "verify_delta": a.VerifyDelta != nil, "navigate": a.Navigate != nil, "combat": a.Combat != nil, "fight": a.Fight != nil, "resolve": a.Resolve != nil}
	block, ok := actionBlocks[a.Type]
	if !ok {
		return fmt.Errorf("unknown action type %q", a.Type)
	}
	if a.Type == node.Combat && a.Fight != nil {
		block = "fight" // the fight by the recipe's combat block
	}
	if err := only(block, blocks); err != nil {
		return fmt.Errorf("action %s: %w", a.Type, err)
	}
	for _, t := range []*Target{a.Target, a.End} {
		if t != nil && t.Node != "" {
			if t.Rect != nil {
				return fmt.Errorf("a target is a node or a rect, not both")
			}
			if err := ref("target", t.Node); err != nil {
				return err
			}
		}
	}
	switch a.Type {
	case ClickKey, LongPressKey, KeyDown, KeyUp:
		if len(a.Keys) == 0 || (a.Type == KeyDown || a.Type == KeyUp) && len(a.Keys) != 1 {
			return fmt.Errorf("%s needs key codes (one for KeyDown/KeyUp)", a.Type)
		}
	case InputText:
		if a.Text == "" {
			return fmt.Errorf("InputText needs text")
		}
	case Swipe:
		if a.End == nil {
			return fmt.Errorf("Swipe needs an end")
		}
	case Scroll:
		if a.DX%120 != 0 || a.DY%120 != 0 || a.DX == 0 && a.DY == 0 {
			return fmt.Errorf("Scroll needs nonzero multiples of 120")
		}
	case node.Require:
		p := *a.Require
		p.Avoid = append(append([]string(nil), p.Avoid...), b.Avoid...)
		if err := p.Validate(); err != nil {
			return err
		}
		if err := readingRefs(p.Readings, ref); err != nil {
			return err
		}
		return macroRefs(p, ref)
	case node.Snapshot:
		if err := a.Snapshot.Validate(); err != nil {
			return err
		}
		return readingRefs(a.Snapshot.Readings, ref)
	case node.VerifyDelta:
		if err := a.VerifyDelta.Validate(); err != nil {
			return err
		}
		return readingRefs(a.VerifyDelta.Readings, ref)
	case node.Navigate:
		return b.validateNavigate(*a.Navigate, ref, attachments)
	case node.Combat:
		if a.Fight != nil {
			if b.Combat == nil || b.State == nil {
				return fmt.Errorf("%s with a fight block needs the recipe's combat and state blocks", node.Combat)
			}
			return b.Combat.Validate(*b.State, *a.Fight)
		}
		if err := a.Combat.Validate(); err != nil {
			return err
		}
		if err := b.checkKeys(node.Combat, a.Combat.Keys()); err != nil {
			return err
		}
		for _, n := range a.Combat.Nodes() {
			if err := ref("combat", n); err != nil {
				return err
			}
		}
		return nil
	case node.Resolve:
		return a.Resolve.Validate()
	}
	return nil
}

func (b Recipe) validateNavigate(p node.NavigateParams, ref func(string, string) error, attachments map[string]Attachment) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if err := b.checkKeys(node.Navigate, p.Keys()); err != nil {
		return err
	}
	if p.Localizer.Coords != nil {
		if err := readingRefs([]node.Reading{*p.Localizer.Coords}, ref); err != nil {
			return err
		}
	}
	for _, r := range p.Reflexes {
		if err := ref("reflex", r); err != nil {
			return err
		}
	}
	for _, sg := range p.FollowSignals() {
		if err := ref("follow signal", sg); err != nil {
			return err
		}
	}
	// A hud_marker leg reads its marker and arrive nodes; it has no route.
	if m := p.Target.Marker; m != nil {
		for _, n := range append([]string{m.Node}, m.Arrive...) {
			if err := ref("marker", n); err != nil {
				return err
			}
		}
		return b.checkMarkerNode(m.Node)
	}
	// A map_route follows the map3d localizer's map, which stays on the
	// machine (~/.aliceloop/maps): there is no attachment to check.
	if p.Target.Kind == node.TargetMapRoute {
		return nil
	}
	a, ok := attachments[p.Target.Route]
	if !ok || a.Kind != KindRoute {
		return fmt.Errorf("navigate route %q is not a route attachment", p.Target.Route)
	}
	if m := p.Localizer.Minimap; m != nil {
		return b.validateMinimap(*m, ref, attachments)
	}
	return nil
}

// validateMinimap checks the minimap localizer's references and that its
// circle lies inside the client area. That the frame's image is a world_map
// and the route is drawn in the frame needs the files: Load checks those.
func (b Recipe) validateMinimap(m node.MinimapSpec, ref func(string, string) error, attachments map[string]Attachment) error {
	if a, ok := attachments[m.Frame]; !ok || a.Kind != KindMapFrame {
		return fmt.Errorf("navigate minimap frame %q is not a map_frame attachment", m.Frame)
	}
	if m.Heading != nil {
		if err := readingRefs([]node.Reading{*m.Heading}, ref); err != nil {
			return err
		}
	}
	if a := m.Anchor; a != nil && !slices.ContainsFunc(b.Attachments, func(at Attachment) bool { return at.Kind == KindImage && at.Path == "image/"+a.Template }) {
		return fmt.Errorf("navigate minimap anchor %q is not an image attachment under image/", a.Template)
	}
	if s := b.ClientSize; len(s) == 2 && !m.Circle().In(image.Rect(0, 0, s[0], s[1])) {
		return fmt.Errorf("navigate minimap circle %v lies outside the %dx%d client area", m.Circle(), s[0], s[1])
	}
	return nil
}

// checkAvoid refuses an OCR Click whose expected label matches an avoided
// label. A Click on an unconstrained OCR recognition could land on any
// text, so it is refused too while Avoid is declared.
func (b Recipe) checkAvoid(n *Node, idx map[string]*Node) error {
	if len(b.Avoid) == 0 || n.Action.Type != Click && n.Action.Type != LongPress {
		return nil
	}
	source := n
	if t := n.Action.Target; t != nil && t.Node != "" {
		source = idx[t.Node]
	} else if t != nil && t.Rect != nil {
		return nil
	}
	if source == nil || source.Recognition.Type != OCR {
		return nil
	}
	if len(source.Recognition.OCR.Expected) == 0 {
		return fmt.Errorf("a click on unconstrained OCR text is refused while avoid labels are declared")
	}
	for _, e := range source.Recognition.OCR.Expected {
		re := regexp.MustCompile(e)
		for _, label := range b.Avoid {
			if re.MatchString(label) {
				return fmt.Errorf("click expected %q matches avoided label %q", e, label)
			}
		}
	}
	return nil
}
