// Package recipe is what `aliceloop run` executes and `aliceloop cook`
// writes (docs/contract.md R). A recipe is a Maa resource directory —
// pipeline/<name>.json for Maa's Tasker, image/ for templates — plus
// recipe.json, this package's Recipe, which the pipeline is generated
// from and which lists the per-game attachments with their hashes.
//
// The types are plain structs with JSON tags and no maps or interfaces, so a
// strict JSON schema can be generated from them for structured model
// output. Nodes are a list, not a map, for the same reason.
//
// Deliberately absent: Maa's Command and Shell actions (compiled data must
// never start processes), and any recorded-input attachment. Routes are
// coordinates the navigation loop closes on, never replayed keystrokes.
package recipe

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/fight"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/state"
)

// Version identifies this format.
const Version = "aliceloop.recipe/1"

// Recipe is one compiled task.
type Recipe struct {
	Version string `json:"version"`
	Name    string `json:"name"`
	// Game is the manifest's game block: what `run` launches and attaches to.
	Game Game `json:"game"`
	// ClientSize is the client area, in pixels, that every ROI, template
	// and pixel count of this recipe is expressed in. A session scales each
	// capture to its short side (Maa maps clicks back), so a window of the
	// same aspect ratio at another size runs unchanged, and one of another
	// aspect ratio is refused before any node runs. Absent, captures are
	// used at their raw size.
	ClientSize []int `json:"client_size,omitempty"`
	// Entry is the node a run posts to Maa's Tasker.
	Entry string `json:"entry"`
	Nodes []Node `json:"nodes"`
	// Screens is the screen catalog; each signature is a node of this recipe.
	Screens []node.ScreenDef `json:"screens,omitempty"`
	// Avoid lists labels no input node may target (a resin purchase). OCR
	// Click nodes are checked statically, AliceRequire also at runtime.
	Avoid       []string     `json:"avoid,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	// Entries is the sequence `run` executes; they leave the generated
	// pipeline unchanged.
	Entries []Entry `json:"entries,omitempty"`
	// Recoveries are the nodes a model-backed resolver may run on a
	// blocker, each with the description the model chooses by; see
	// Recovery.
	Recoveries []Recovery `json:"recoveries,omitempty"`
	// SelfCalibrate, when set, makes `run` measure the camera's mouse gain
	// before the first entry; see SelfCalibrate.
	SelfCalibrate *SelfCalibrate `json:"self_calibrate,omitempty"`
	// State declares the run's estimated state: its readings and fields
	// (pkg/state, docs/state-design.md). AliceState nodes judge it.
	State *state.Spec `json:"state,omitempty"`
	// Combat is the game's profile for fights (pkg/fight,
	// docs/combat.md): what the game does itself and the conditions on the
	// state a fight reads. AliceCombat nodes with a fight block use it.
	Combat *fight.Spec `json:"combat,omitempty"`
}

// StateSpec is the recipe's state declaration, nil without one.
func (b Recipe) StateSpec() *state.Spec { return b.State }

// CombatSpec is the recipe's combat block, nil when it has none.
func (b Recipe) CombatSpec() *fight.Spec { return b.Combat }

// Node is one Maa pipeline node.
type Node struct {
	Name        string      `json:"name"`
	Recognition Recognition `json:"recognition"`
	Action      Action      `json:"action"`
	Next        []Ref       `json:"next,omitempty"`
	OnError     []Ref       `json:"on_error,omitempty"`
	// Maa node timing, in milliseconds. TimeoutMS bounds the search of this
	// node's next list (Maa default 20000, -1 waits forever and is refused
	// here); RateLimitMS is the minimum round time (default 1000).
	TimeoutMS   *int `json:"timeout_ms,omitempty"`
	RateLimitMS *int `json:"rate_limit_ms,omitempty"`
	PreDelayMS  *int `json:"pre_delay_ms,omitempty"`
	PostDelayMS *int `json:"post_delay_ms,omitempty"`
	// MaxHit skips the node after that many hits; Inverse negates the
	// recognition (and disables clicking its box).
	MaxHit  *int     `json:"max_hit,omitempty"`
	Inverse bool     `json:"inverse,omitempty"`
	Anchor  []string `json:"anchor,omitempty"`
}

// Ref is a next/on_error entry. JumpBack returns to the referring node
// after the target's chain completes (Maa's replacement for interrupt);
// Anchor resolves Node as an anchor name.
type Ref struct {
	Node     string `json:"node"`
	JumpBack bool   `json:"jump_back,omitempty"`
	Anchor   bool   `json:"anchor,omitempty"`
}

// Recognition types: Maa's own, then AliceLoop's custom recognitions.
const (
	DirectHit     = "DirectHit"
	OCR           = "OCR"
	TemplateMatch = "TemplateMatch"
	FeatureMatch  = "FeatureMatch"
	ColorMatch    = "ColorMatch"
	// NeuralNetworkClassify runs an image classifier model over the ROI
	// (the whole frame without one); see ClassifyParams.
	NeuralNetworkClassify = "NeuralNetworkClassify"
	And                   = "And"
	Or                    = "Or"
)

// Recognition holds exactly the parameter block its Type needs.
type Recognition struct {
	Type     string              `json:"type"`
	ROI      *[4]int             `json:"roi,omitempty"`
	OCR      *OCRParams          `json:"ocr,omitempty"`
	Image    *ImageParams        `json:"image,omitempty"`
	Color    *ColorParams        `json:"color,omitempty"`
	Classify *ClassifyParams     `json:"classify,omitempty"`
	AllOf    []string            `json:"all_of,omitempty"`
	AnyOf    []string            `json:"any_of,omitempty"`
	Screen   *node.ScreenParams  `json:"screen,omitempty"`
	Compare  *node.CompareParams `json:"compare,omitempty"`
	Decide   *node.DecideParams  `json:"decide,omitempty"`
	Heading  *node.HeadingParams `json:"heading,omitempty"`
	Bearing  *node.BearingParams `json:"bearing,omitempty"`
	Absent   *node.AbsentParams  `json:"absent,omitempty"`
	State    *state.Params       `json:"state,omitempty"`
}

// OCRParams mirror Maa's OCR fields. Expected entries are regular
// expressions (Maa searches; anchor with ^…$ for exact labels).
type OCRParams struct {
	Expected  []string    `json:"expected,omitempty"`
	Threshold float64     `json:"threshold,omitempty"`
	Replace   [][2]string `json:"replace,omitempty"`
	OrderBy   string      `json:"order_by,omitempty"`
	Index     int         `json:"index,omitempty"`
	OnlyRec   bool        `json:"only_rec,omitempty"`
	// ColorFilter names a ColorMatch node: Maa binarizes the crop by that
	// node's colours before reading it (Maa 5.8+), so text of one colour
	// is read and text of another, a struck-through grey line, is not.
	ColorFilter string `json:"color_filter,omitempty"`
}

// ImageParams serve TemplateMatch and FeatureMatch. Templates are paths
// under the recipe's image/ directory.
type ImageParams struct {
	Templates []string  `json:"templates"`
	Threshold []float64 `json:"threshold,omitempty"` // TemplateMatch
	Method    int       `json:"method,omitempty"`    // TemplateMatch: 5, 3 or 10001
	GreenMask bool      `json:"green_mask,omitempty"`
	Count     int       `json:"count,omitempty"`    // FeatureMatch minimum matches
	Detector  string    `json:"detector,omitempty"` // FeatureMatch: SIFT, KAZE, AKAZE, BRISK, ORB
	Ratio     float64   `json:"ratio,omitempty"`    // FeatureMatch KNN ratio
	OrderBy   string    `json:"order_by,omitempty"`
	Index     int       `json:"index,omitempty"`
}

// ColorParams mirror Maa's ColorMatch.
type ColorParams struct {
	Method    int     `json:"method,omitempty"` // 4 RGB, 40 HSV, 6 GRAY
	Lower     [][]int `json:"lower"`
	Upper     [][]int `json:"upper"`
	Count     int     `json:"count,omitempty"`
	Connected bool    `json:"connected,omitempty"`
}

// ClassifyParams name a classifier model and the classes that hit. Model
// is the model's name (pkg/classifier: `aliceloop runtime install` puts
// NAME.onnx under the runtime resource's model/classify, where Maa looks);
// Labels are its class names by output index, by default the table's;
// Expected are the labels whose winning class hits. Maa's scores are
// softmaxed again over an already-softmaxed output (a confident class reads
// about 0.58 of three), so there is no threshold: the top class decides.
type ClassifyParams struct {
	Model    string   `json:"model"`
	Labels   []string `json:"labels,omitempty"`
	Expected []string `json:"expected"`
}

// Action types: Maa's own, then AliceLoop's custom actions.
const (
	DoNothing    = "DoNothing"
	Click        = "Click"
	LongPress    = "LongPress"
	Swipe        = "Swipe"
	Scroll       = "Scroll"
	ClickKey     = "ClickKey"
	LongPressKey = "LongPressKey"
	KeyDown      = "KeyDown"
	KeyUp        = "KeyUp"
	InputText    = "InputText"
	StopTask     = "StopTask"
)

// Action holds exactly the parameter block its Type needs.
type Action struct {
	Type        string                  `json:"type"`
	Target      *Target                 `json:"target,omitempty"` // Click, LongPress, Scroll, Swipe begin
	End         *Target                 `json:"end,omitempty"`    // Swipe end
	DurationMS  int                     `json:"duration_ms,omitempty"`
	Keys        []int                   `json:"keys,omitempty"` // controller key codes
	Text        string                  `json:"text,omitempty"`
	DX          int                     `json:"dx,omitempty"`
	DY          int                     `json:"dy,omitempty"`
	Require     *node.RequireParams     `json:"require,omitempty"`
	Snapshot    *node.SnapshotParams    `json:"snapshot,omitempty"`
	VerifyDelta *node.VerifyDeltaParams `json:"verify_delta,omitempty"`
	Navigate    *node.NavigateParams    `json:"navigate,omitempty"`
	Combat      *node.CombatParams      `json:"combat,omitempty"`
	// Fight makes AliceCombat fight by the recipe's combat block
	// (pkg/fight) in place of Combat's own parameters.
	Fight   *fight.Params       `json:"fight,omitempty"`
	Resolve *node.ResolveParams `json:"resolve,omitempty"`
}

// Target is where an action lands: the node's own box (both empty), the box
// another node recognized, or a fixed rectangle; Offset is added.
type Target struct {
	Node   string  `json:"node,omitempty"`
	Rect   *[4]int `json:"rect,omitempty"`
	Offset *[4]int `json:"offset,omitempty"`
}

var nodeName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,96}$`)

func (b Recipe) index() map[string]*Node {
	out := make(map[string]*Node, len(b.Nodes))
	for i := range b.Nodes {
		out[b.Nodes[i].Name] = &b.Nodes[i]
	}
	return out
}

// Catalog is the recipe's screen catalog.
func (b Recipe) Catalog() node.Catalog { return node.Catalog{Screens: b.Screens} }

// Validate checks the whole recipe before anything runs: names and
// references, the game block and the entries, parameter blocks against their
// types, every custom node's own validation, attachments, and the static
// avoid rule.
func (b Recipe) Validate() error {
	if b.Version != Version {
		return fmt.Errorf("recipe version must be %s", Version)
	}
	if !nodeName.MatchString(b.Name) {
		return fmt.Errorf("recipe needs a name")
	}
	if s := b.ClientSize; len(s) != 0 && (len(s) != 2 || s[0] < 320 || s[1] < 180 || s[0] > 16384 || s[1] > 16384) {
		return fmt.Errorf("client_size must be [width, height] in pixels, at least 320x180")
	}
	if len(b.Nodes) == 0 || len(b.Nodes) > 2000 {
		return fmt.Errorf("recipe needs 1–2000 nodes")
	}
	idx := map[string]*Node{}
	for i := range b.Nodes {
		n := &b.Nodes[i]
		if !nodeName.MatchString(n.Name) {
			return fmt.Errorf("invalid node name %q", n.Name)
		}
		if idx[n.Name] != nil {
			return fmt.Errorf("duplicate node %s", n.Name)
		}
		idx[n.Name] = n
	}
	if idx[b.Entry] == nil {
		return fmt.Errorf("entry node %q is not defined", b.Entry)
	}
	if len(b.Screens) > 0 {
		if err := b.Catalog().Validate(); err != nil {
			return err
		}
		for _, s := range b.Screens {
			if idx[s.Signature] == nil {
				return fmt.Errorf("screen %s signature node %s is not defined", s.Name, s.Signature)
			}
		}
	}
	screens := map[string]bool{}
	for _, s := range b.Screens {
		screens[s.Name] = true
	}
	if err := b.Game.validate(screens); err != nil {
		return err
	}
	if err := b.validateEntries(idx); err != nil {
		return err
	}
	if err := b.validateRecoveries(idx); err != nil {
		return err
	}
	if err := b.validateSelfCalibrate(idx); err != nil {
		return err
	}
	if b.Combat != nil {
		if b.State == nil {
			return fmt.Errorf("the combat block reads the recipe's state: declare a state block")
		}
		if err := b.Combat.Validate(*b.State, fight.Params{TimeoutMS: 1}); err != nil {
			return err
		}
		if err := b.checkKeys("combat", b.Combat.Keyed()); err != nil {
			return err
		}
	}
	if b.State != nil {
		if idx[StallNode] != nil {
			return fmt.Errorf("node %s is the engine's stall candidate; name yours otherwise", StallNode)
		}
		if err := b.State.Validate(func(name string) bool { return idx[name] != nil }); err != nil {
			return err
		}
		for _, e := range b.State.Effects {
			if idx[e.Node] == nil {
				return fmt.Errorf("state effect of undefined node %q", e.Node)
			}
		}
	}
	for _, a := range b.Avoid {
		if strings.TrimSpace(a) == "" {
			return fmt.Errorf("avoid entries must not be blank")
		}
	}
	attachments, err := b.validateAttachments()
	if err != nil {
		return err
	}
	for i := range b.Nodes {
		if err := b.validateNode(&b.Nodes[i], idx, attachments); err != nil {
			return fmt.Errorf("node %s: %w", b.Nodes[i].Name, err)
		}
	}
	return nil
}
