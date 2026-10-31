package harness

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/jsonschema"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// RecipeGetArgs is recipe_get.
type RecipeGetArgs struct {
	Part string  `json:"part"`
	Node *string `json:"node"`
}

// PatchArgs is recipe_patch.
type PatchArgs struct {
	Ops               []PatchOp       `json:"ops"`
	Assumptions       []NewAssumption `json:"assumptions"`
	VerifyAssumptions []VerifyArg     `json:"verify_assumptions"`
}

// NewAssumption is an unmeasured value or fact the patch rests on.
type NewAssumption struct {
	Field      *string `json:"field"`
	Assumption string  `json:"assumption"`
	Reason     string  `json:"reason"`
	Verify     string  `json:"verify"`
}

// VerifyArg closes an assumption with live evidence.
type VerifyArg struct {
	ID       string `json:"id"`
	Evidence string `json:"evidence"`
}

var patchAnnotations = jsonschema.Annotations{
	"PatchArgs.ops":        {MaxItems: jsonschema.Int(64), Description: "Applied in order to a copy; kept only if the result validates and every new frame-space value is measured or assumed."},
	"PatchOp.op":           {Enum: []any{opPutNode, opRemoveNode, opPutScreen, opRemoveScreen, opSet, opPutAttachment, opRemoveAttachment, opJSONPatch}},
	"PatchOp.name":         {Description: "remove_node/remove_screen/remove_attachment: the name or id; set: one of name, entry, game, client_size, avoid, entries; otherwise null."},
	"PatchOp.value":        {Description: "JSON text: put_node a recipe node, put_screen {name, signature}, put_attachment {id, kind, path, source} for a file already in the recipe directory (its digest is computed; an attached map image registers as kind world_map from its attachments/ copy), set the field's value, json_patch an RFC 6902 array; null for removals."},
	"NewAssumption.field":  {Description: "The frame-space value this covers, as \"<node>/recognition.roi\", \"<node>/recognition.color\", \"<node>/recognition.image.templates\", \"<node>/recognition.heading.roi\", \"<node>/recognition.heading.color\", \"<node>/action.target.rect\", \"<node>/action.end.rect\", \"<node>/action.navigate.localizer.minimap\", \"<node>/action.navigate.localizer.minimap.anchor\", \"<node>/action.navigate.localizer.minimap.anchor.template\" or \"client_size\"; null for a stated fact."},
	"NewAssumption.verify": {Description: "The observation or run that will confirm it."},
}

func (b *Build) recipeTools() {
	define(b, "recipe_get", "Read the recipe: summary, manifest (game, client_size, entries, avoid), screens, one node, or full JSON.",
		jsonschema.Annotations{"RecipeGetArgs.part": {Enum: []any{"summary", "manifest", "screens", "node", "full"}}, "RecipeGetArgs.node": {Description: "The node for part node; otherwise null."}}, false, false, b.recipeGet)
	define(b, "recipe_patch", "Change the recipe. Refused, with the validator's error or the unmeasured values, unless the result validates, the pipeline generates and every new or changed frame-space value (roi, rect, colour bounds, template, client_size) was measured on a live frame or is named by an entry of assumptions.",
		patchAnnotations, false, false, b.recipePatch)
	define(b, "recipe_check", "Validate the recipe on disk (recipe.Load: schema, references, avoid rule, digests, pipeline) and list the open done criteria.",
		nil, false, false, b.recipeCheck)
}

func (b *Build) recipeGet(_ context.Context, _ *Call, a RecipeGetArgs) (any, string, error) {
	if b.recipe == nil {
		return map[string]any{"recipe": nil, "note": "no recipe.json yet; recipe_patch creates it"}, "no recipe", nil
	}
	r := b.recipe
	switch a.Part {
	case "summary":
		return map[string]any{"summary": recipeSummary(r, 400)}, "summary", nil
	case "manifest":
		return map[string]any{"name": r.Name, "entry": r.Entry, "game": r.Game, "client_size": r.ClientSize, "entries": r.Entries, "avoid": r.Avoid, "attachments": r.Attachments}, "manifest", nil
	case "screens":
		return map[string]any{"screens": r.Screens}, fmt.Sprintf("%d screens", len(r.Screens)), nil
	case "node":
		n := index(r)[deref(a.Node)]
		if n == nil {
			return nil, "", refuse("no node %q", deref(a.Node))
		}
		return n, n.Name, nil
	default:
		return r, fmt.Sprintf("%d nodes", len(r.Nodes)), nil
	}
}

func (b *Build) recipePatch(_ context.Context, c *Call, a PatchArgs) (any, string, error) {
	if len(a.Ops) == 0 && len(a.Assumptions) == 0 && len(a.VerifyAssumptions) == 0 {
		return nil, "", refuse("the patch is empty")
	}
	for i, v := range a.VerifyAssumptions {
		if err := b.verifyAssumption(v); err != nil {
			return nil, "", refuse("verify_assumptions[%d]: %v", i, err)
		}
	}
	for i, n := range a.Assumptions {
		if strings.TrimSpace(n.Assumption) == "" || strings.TrimSpace(n.Reason) == "" || strings.TrimSpace(n.Verify) == "" {
			return nil, "", refuse("assumptions[%d]: assumption, reason and verify must not be blank", i)
		}
	}
	prev := b.recipe
	var changes []string
	if len(a.Ops) > 0 {
		next, ch, err := applyOps(b.draft(), b.S.RecipeDir, a.Ops)
		if err != nil {
			return nil, "", refuse("%v", err)
		}
		if err := next.Validate(); err != nil {
			return nil, "", refuse("recipe.Validate: %v", err)
		}
		if _, err := next.MaaPipeline(); err != nil {
			return nil, "", refuse("pipeline generation: %v", err)
		}
		assumed := map[string]bool{}
		for _, n := range a.Assumptions {
			assumed[deref(n.Field)] = true
		}
		for _, old := range b.S.Assumptions {
			if old.Open() {
				assumed[old.Field] = true
			}
		}
		var missing []string
		for _, v := range unmeasured(prev, next, b.S.Measurements) {
			if !assumed[v.Field] {
				missing = append(missing, fmt.Sprintf("%s = %s", v.Field, v.key))
			}
		}
		if len(missing) > 0 {
			slices.Sort(missing)
			return nil, "", refuse("unmeasured frame-space values (measure each on a live frame with ocr/template_match/color_match or crop_template, or name it in assumptions): %s", strings.Join(slices.Compact(missing), "; "))
		}
		if err := b.writeRecipe(next); err != nil {
			return nil, "", err
		}
		changes = ch
	}
	var added []string
	for _, n := range a.Assumptions {
		id := fmt.Sprintf("as-%d", len(b.S.Assumptions)+1)
		b.S.Assumptions = append(b.S.Assumptions, Assumption{ID: id, Field: deref(n.Field), Assumption: n.Assumption, Reason: n.Reason, Verify: n.Verify})
		added = append(added, id)
	}
	for _, v := range a.VerifyAssumptions {
		for i := range b.S.Assumptions {
			if b.S.Assumptions[i].ID == v.ID {
				b.S.Assumptions[i].Evidence = v.Evidence
			}
		}
	}
	summary := strings.Join(changes, ", ")
	if len(added) > 0 {
		summary = strings.TrimPrefix(summary+", assumptions "+strings.Join(added, " "), ", ")
	}
	return map[string]any{"applied": changes, "assumptions_added": added, "verified": len(a.VerifyAssumptions), "done": b.done().Open}, summary, nil
}

// verifyAssumption checks that evidence exists and is live: a run, a live
// image or a measurement call on one.
func (b *Build) verifyAssumption(v VerifyArg) error {
	found := false
	for _, a := range b.S.Assumptions {
		found = found || a.ID == v.ID
	}
	if !found {
		return fmt.Errorf("no assumption %q", v.ID)
	}
	if slices.Contains(b.S.Runs, v.Evidence) {
		return nil
	}
	if info, ok := b.images.info(v.Evidence); ok && info.Live {
		return nil
	}
	for _, r := range b.S.Rounds {
		for _, c := range r.Calls {
			if c.Evidence() == v.Evidence && c.Executed && !c.Refused && !c.Failed {
				return nil
			}
		}
	}
	return fmt.Errorf("evidence %q is not a run, a live image or a successful call of this session", v.Evidence)
}

func (b *Build) recipeCheck(_ context.Context, _ *Call, _ Empty) (any, string, error) {
	if b.recipe == nil {
		return map[string]any{"ok": false, "error": "no recipe.json yet"}, "no recipe", nil
	}
	_, err := recipe.Load(b.S.RecipeDir)
	report := b.done()
	out := map[string]any{"ok": err == nil, "done": report}
	summary := "ok"
	if err != nil {
		out["error"] = err.Error()
		summary = "fails: " + err.Error()
	}
	return out, fmt.Sprintf("%s; %d criteria open", summary, len(report.Open)), nil
}

// recipeSummary is the compact recipe view of the status message.
func recipeSummary(r *recipe.Recipe, maxNodes int) string {
	var s strings.Builder
	fmt.Fprintf(&s, "name %s, entry %s, client_size %v\n", r.Name, r.Entry, r.ClientSize)
	fmt.Fprintf(&s, "game %+v\n", r.Game)
	var entries []string
	for _, e := range r.Entries {
		opt := ""
		if e.Optional {
			opt = " optional"
		}
		entries = append(entries, fmt.Sprintf("%s (%s%s)", e.Name, e.Timeout, opt))
	}
	fmt.Fprintf(&s, "entries: %s\n", strings.Join(entries, ", "))
	var screens []string
	for _, sc := range r.Screens {
		screens = append(screens, sc.Name+"="+sc.Signature)
	}
	fmt.Fprintf(&s, "screens: %s\navoid: %v\n", strings.Join(screens, ", "), r.Avoid)
	fmt.Fprintf(&s, "nodes (%d):\n", len(r.Nodes))
	for i, n := range r.Nodes {
		if i == maxNodes {
			fmt.Fprintf(&s, "… %d more (recipe_get)\n", len(r.Nodes)-maxNodes)
			break
		}
		var next []string
		for _, ref := range n.Next {
			next = append(next, ref.Node)
		}
		line := fmt.Sprintf("  %s: %s → %s", n.Name, n.Recognition.Type, n.Action.Type)
		if n.Recognition.ROI != nil {
			line += fmt.Sprintf(" roi %v", *n.Recognition.ROI)
		}
		if n.Recognition.OCR != nil && len(n.Recognition.OCR.Expected) > 0 {
			line += fmt.Sprintf(" %q", n.Recognition.OCR.Expected)
		}
		if len(next) > 0 {
			line += " next [" + strings.Join(next, " ") + "]"
		}
		s.WriteString(line + "\n")
	}
	return s.String()
}
