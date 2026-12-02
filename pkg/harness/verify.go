package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func digestOf(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// catalogDigest covers what a classification depends on: the catalog and
// every signature node.
func catalogDigest(r *recipe.Recipe) string {
	idx := index(r)
	parts := []any{r.Screens}
	for _, s := range r.Screens {
		if n := idx[s.Signature]; n != nil {
			parts = append(parts, references(r, n.Name))
		}
	}
	return digestOf(parts)
}

func index(r *recipe.Recipe) map[string]*recipe.Node {
	out := make(map[string]*recipe.Node, len(r.Nodes))
	for i := range r.Nodes {
		out[r.Nodes[i].Name] = &r.Nodes[i]
	}
	return out
}

// references is name's node and every node it references, transitively,
// through any string field equal to a node name (next, on_error, And/Or,
// readings, targets, candidates). It over-approximates on purpose: a pass
// or a confirmation goes stale when anything it might depend on changed.
func references(r *recipe.Recipe, names ...string) []recipe.Node {
	idx := index(r)
	seen := map[string]bool{}
	var out []recipe.Node
	queue := append([]string(nil), names...)
	screens := false
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		n := idx[name]
		if n == nil || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, *n)
		if n.Recognition.Type == node.Screen && !screens {
			screens = true
			for _, s := range r.Screens {
				queue = append(queue, s.Signature)
			}
		}
		var doc any
		b, _ := json.Marshal(n)
		_ = json.Unmarshal(b, &doc)
		walkStrings(doc, func(s string) {
			if idx[s] != nil && !seen[s] {
				queue = append(queue, s)
			}
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func walkStrings(v any, f func(string)) {
	switch x := v.(type) {
	case string:
		f(x)
	case []any:
		for _, e := range x {
			walkStrings(e, f)
		}
	case map[string]any:
		for _, e := range x {
			walkStrings(e, f)
		}
	}
}

// entryDigest is what an entry's pass depends on.
func entryDigest(r *recipe.Recipe, entry string) string {
	return digestOf([]any{references(r, entry), r.Screens, r.Avoid, r.ClientSize, r.Game.StartScreen})
}

// nodeDigest is what a node's confirmation depends on.
func nodeDigest(r *recipe.Recipe, name string) string { return digestOf(references(r, name)) }

// inputActions are the action types that send input to the game.
var inputActions = map[string]bool{
	recipe.Click: true, recipe.LongPress: true, recipe.Swipe: true, recipe.Scroll: true, recipe.ClickKey: true,
	recipe.LongPressKey: true, recipe.KeyDown: true, recipe.KeyUp: true, recipe.InputText: true,
	node.Require: true, node.Navigate: true, node.Combat: true,
}

// inputNodes lists the nodes reachable from entry that send input.
func inputNodes(r *recipe.Recipe, entry string) []recipe.Node {
	var out []recipe.Node
	for _, n := range references(r, entry) {
		if inputActions[n.Action.Type] {
			out = append(out, n)
		}
	}
	return out
}

// gates are what must have held on a live frame before an input node may
// act: its own recognition, the screens an AliceScreen recognition expects,
// the node its target names and AliceRequire's readings.
func gates(n recipe.Node) (nodes, screens []string) {
	switch n.Recognition.Type {
	case recipe.DirectHit:
	case node.Screen:
		for _, s := range n.Recognition.Screen.Expect {
			if s != node.ScreenUnknown {
				screens = append(screens, s)
			}
		}
	default:
		nodes = append(nodes, n.Name)
	}
	if t := n.Action.Target; t != nil && t.Node != "" {
		nodes = append(nodes, t.Node)
	}
	if p := n.Action.Require; p != nil {
		for _, rd := range p.Readings {
			nodes = append(nodes, rd.Node)
		}
	}
	return nodes, screens
}

// needsConfirmation reports whether a node carries frame-space data or is a
// screen signature: such nodes must hit on a live frame.
func needsConfirmation(r *recipe.Recipe, n recipe.Node) bool {
	for _, s := range r.Screens {
		if s.Signature == n.Name {
			return true
		}
	}
	return len(frameValues(n, nil)) > 0
}

// Report is the done criteria (docs/contract.md C10) evaluated now.
type Report struct {
	Verified bool     `json:"verified"`
	Open     []string `json:"open,omitempty"`
}

func (r Report) String() string {
	if r.Verified {
		return "all done criteria hold"
	}
	const limit = 25
	lines := r.Open
	more := ""
	if len(lines) > limit {
		more = fmt.Sprintf("\n- … %d more (recipe_check lists all)", len(lines)-limit)
		lines = lines[:limit]
	}
	return "- " + strings.Join(lines, "\n- ") + more
}

// done evaluates the done criteria on the recipe as it is on disk.
func (b *Build) done() Report { return evaluate(b.S, b.recipe) }

// evaluate is done for a session s and its recipe r (nil before the first
// patch).
func evaluate(s *Session, r *recipe.Recipe) Report {
	var open []string
	if r == nil {
		return Report{Open: []string{"no recipe yet: write one with recipe_patch"}}
	}
	if _, err := recipe.Load(s.RecipeDir); err != nil {
		open = append(open, "recipe check fails: "+err.Error())
	}
	if len(r.Entries) == 0 {
		open = append(open, "the manifest lists no entries")
	}
	if r.Game.StartScreen == "" {
		open = append(open, "game.start_screen is not set")
	}
	if len(r.ClientSize) != 2 {
		open = append(open, "client_size is not set")
	} else if s.Measurements.Sizes[sizeKey(r.ClientSize[0], r.ClientSize[1])] == "" {
		open = append(open, fmt.Sprintf("client_size %v does not equal a live frame's size", r.ClientSize))
	}
	seen := map[string]bool{}
	for _, e := range r.Entries {
		if seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		p, ok := s.Passes[e.Name]
		switch {
		case !ok:
			open = append(open, "entry "+e.Name+": no passing run from the start screen")
		case p.Digest != entryDigest(r, e.Name):
			open = append(open, "entry "+e.Name+": its pass ("+p.Run+") is stale, a node it reaches changed")
		case p.ObserveOnly && len(inputNodes(r, e.Name)) > 0:
			open = append(open, "entry "+e.Name+": passed only observe_only, but it sends input")
		}
	}
	cat := catalogDigest(r)
	for _, sc := range r.Screens {
		if c, ok := s.Confirmations["screen:"+sc.Name]; !ok || c.Digest != cat {
			open = append(open, "screen "+sc.Name+": not classified on a live frame since the catalog last changed")
		}
	}
	for _, n := range r.Nodes {
		if !needsConfirmation(r, n) {
			continue
		}
		if c, ok := s.Confirmations["node:"+n.Name]; !ok || c.Digest != nodeDigest(r, n.Name) {
			open = append(open, "node "+n.Name+": has not hit on a live frame in its current definition")
		}
	}
	for _, a := range s.Assumptions {
		if a.Open() {
			open = append(open, "assumption "+a.ID+" open: "+a.Assumption)
		}
	}
	return Report{Verified: len(open) == 0, Open: open}
}

// confirmNode records a hit of a node on a live frame. It closes the
// node's assumptions about recognition fields, and about action fields
// only when acted is set: the node's action ran in a passing run.
func (b *Build) confirmNode(name, evidence, image string, acted bool) {
	if b.recipe == nil || index(b.recipe)[name] == nil {
		return
	}
	b.S.Confirmations["node:"+name] = Confirmation{Evidence: evidence, Image: image, Digest: nodeDigest(b.recipe, name), At: time.Now().UTC()}
	for i, a := range b.S.Assumptions {
		field, ok := strings.CutPrefix(a.Field, name+"/")
		if a.Open() && ok && (acted || strings.HasPrefix(field, "recognition.")) {
			b.S.Assumptions[i].Evidence = evidence
		}
	}
}

// confirmScreen records a live classification, which also confirms the
// screen's signature (it was the one signature that hit); it enables input
// tools once the start screen was seen.
func (b *Build) confirmScreen(screen, evidence, image string) {
	if b.recipe == nil || screen == "" || screen == node.ScreenUnknown || screen == node.ScreenAmbiguous {
		return
	}
	b.S.Confirmations["screen:"+screen] = Confirmation{Evidence: evidence, Image: image, Digest: catalogDigest(b.recipe), At: time.Now().UTC()}
	for _, s := range b.recipe.Screens {
		if s.Name == screen {
			b.confirmNode(s.Signature, evidence, image, false)
		}
	}
	if screen == b.recipe.Game.StartScreen && b.S.StartScreenSeen == "" {
		b.S.StartScreenSeen = firstNonEmpty(image, evidence)
	}
}

// confirmed reports whether the node or screen holds a current confirmation.
func (b *Build) confirmed(key string) bool {
	c, ok := b.S.Confirmations[key]
	if !ok || b.recipe == nil {
		return false
	}
	if name, isScreen := strings.CutPrefix(key, "screen:"); isScreen {
		return b.recipe.Catalog().Has(name) && c.Digest == catalogDigest(b.recipe)
	}
	return c.Digest == nodeDigest(b.recipe, strings.TrimPrefix(key, "node:"))
}

// CookRecord is cook.json, written next to recipe.json when a cook ends.
type CookRecord struct {
	Version       string                  `json:"version"`
	From          *Base                   `json:"from,omitempty"`
	Attachments   []Attachment            `json:"attachments,omitempty"`
	Imported      []ImportedRun           `json:"imported_runs,omitempty"`
	Status        string                  `json:"status"`
	Cap           string                  `json:"cap,omitempty"`
	EngineGap     *EngineGap              `json:"engine_gap,omitempty"`
	Reason        string                  `json:"reason,omitempty"`
	Session       string                  `json:"session"`
	SessionDir    string                  `json:"session_dir"`
	RecipeDigest  string                  `json:"recipe_digest,omitempty"`
	Open          []string                `json:"open,omitempty"`
	Passes        map[string]EntryPass    `json:"passes"`
	Confirmations map[string]Confirmation `json:"confirmations"`
	Assumptions   []Assumption            `json:"assumptions"`
	Counters      Counters                `json:"counters"`
	Started       time.Time               `json:"started"`
	Ended         time.Time               `json:"ended"`
}

func (b *Build) writeRecord(report Report) error {
	rec := CookRecord{Version: SessionVersion, From: b.S.From, Attachments: b.S.Attachments, Imported: b.S.Imported, Status: b.S.Status, Cap: b.S.Cap, EngineGap: b.S.Gap, Reason: b.S.Reason,
		Session: b.S.ID, SessionDir: b.Dir, Open: report.Open, Passes: b.S.Passes, Confirmations: b.S.Confirmations,
		Assumptions: b.S.Assumptions, Counters: b.S.Counters, Started: b.S.Created, Ended: time.Now().UTC()}
	if raw, err := os.ReadFile(filepath.Join(b.S.RecipeDir, recipe.ManifestFile)); err == nil {
		rec.RecipeDigest = recipe.Hash(raw)
	}
	if rec.Assumptions == nil {
		rec.Assumptions = []Assumption{}
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(b.S.RecipeDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(b.S.RecipeDir, RecordFile), append(data, '\n'), 0o644)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
