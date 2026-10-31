package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// PatchOp is one recipe_patch operation; Value is JSON text.
type PatchOp struct {
	Op    string  `json:"op"`
	Name  *string `json:"name"`
	Value *string `json:"value"`
}

// Patch operations.
const (
	opPutNode          = "put_node"
	opRemoveNode       = "remove_node"
	opPutScreen        = "put_screen"
	opRemoveScreen     = "remove_screen"
	opSet              = "set"
	opPutAttachment    = "put_attachment"
	opRemoveAttachment = "remove_attachment"
	opJSONPatch        = "json_patch"
)

var settable = []string{"name", "entry", "game", "client_size", "avoid", "entries"}

func strictDecode(text string, v any) error {
	d := json.NewDecoder(strings.NewReader(text))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}

func clone(r *recipe.Recipe) (*recipe.Recipe, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var out recipe.Recipe
	return &out, strictDecode(string(b), &out)
}

// applyOps applies ops to a copy of r and lists what changed. dir is the
// recipe directory, where put_attachment's files must already be.
func applyOps(r *recipe.Recipe, dir string, ops []PatchOp) (*recipe.Recipe, []string, error) {
	out, err := clone(r)
	if err != nil {
		return nil, nil, err
	}
	var changes []string
	for i, op := range ops {
		name, value := deref(op.Name), deref(op.Value)
		fail := func(err error) error { return fmt.Errorf("ops[%d] %s: %w", i, op.Op, err) }
		switch op.Op {
		case opPutNode:
			var n recipe.Node
			if err := strictDecode(value, &n); err != nil {
				return nil, nil, fail(err)
			}
			if j := slices.IndexFunc(out.Nodes, func(m recipe.Node) bool { return m.Name == n.Name }); j >= 0 {
				out.Nodes[j] = n
				changes = append(changes, "replaced node "+n.Name)
			} else {
				out.Nodes = append(out.Nodes, n)
				changes = append(changes, "added node "+n.Name)
			}
		case opRemoveNode:
			j := slices.IndexFunc(out.Nodes, func(m recipe.Node) bool { return m.Name == name })
			if j < 0 {
				return nil, nil, fail(fmt.Errorf("no node %q", name))
			}
			out.Nodes = slices.Delete(out.Nodes, j, j+1)
			changes = append(changes, "removed node "+name)
		case opPutScreen:
			var s node.ScreenDef
			if err := strictDecode(value, &s); err != nil {
				return nil, nil, fail(err)
			}
			if j := slices.IndexFunc(out.Screens, func(m node.ScreenDef) bool { return m.Name == s.Name }); j >= 0 {
				out.Screens[j] = s
				changes = append(changes, "replaced screen "+s.Name)
			} else {
				out.Screens = append(out.Screens, s)
				changes = append(changes, "added screen "+s.Name)
			}
		case opRemoveScreen:
			j := slices.IndexFunc(out.Screens, func(m node.ScreenDef) bool { return m.Name == name })
			if j < 0 {
				return nil, nil, fail(fmt.Errorf("no screen %q", name))
			}
			out.Screens = slices.Delete(out.Screens, j, j+1)
			changes = append(changes, "removed screen "+name)
		case opSet:
			if err := setField(out, name, value); err != nil {
				return nil, nil, fail(err)
			}
			changes = append(changes, "set "+name)
		case opPutAttachment:
			var a struct {
				ID     string `json:"id"`
				Kind   string `json:"kind"`
				Path   string `json:"path"`
				Source string `json:"source"`
			}
			if err := strictDecode(value, &a); err != nil {
				return nil, nil, fail(err)
			}
			clean := path.Clean(a.Path)
			if clean != a.Path || path.IsAbs(clean) || strings.HasPrefix(clean, "..") {
				return nil, nil, fail(fmt.Errorf("path must be a clean relative slash path inside the recipe"))
			}
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(clean)))
			if err != nil {
				return nil, nil, fail(fmt.Errorf("the file must already be in the recipe directory: %w", err))
			}
			if err := checkAttachmentFile(a.Kind, clean, data); err != nil {
				return nil, nil, fail(err)
			}
			att := recipe.Attachment{ID: a.ID, Kind: a.Kind, Path: a.Path, SHA256: recipe.Hash(data), Source: a.Source}
			if j := slices.IndexFunc(out.Attachments, func(m recipe.Attachment) bool { return m.ID == a.ID }); j >= 0 {
				out.Attachments[j] = att
			} else {
				out.Attachments = append(out.Attachments, att)
			}
			changes = append(changes, "put attachment "+a.ID)
		case opRemoveAttachment:
			j := slices.IndexFunc(out.Attachments, func(a recipe.Attachment) bool { return a.ID == name })
			if j < 0 {
				return nil, nil, fail(fmt.Errorf("no attachment %q", name))
			}
			out.Attachments = slices.Delete(out.Attachments, j, j+1)
			changes = append(changes, "removed attachment "+name)
		case opJSONPatch:
			patched, err := jsonPatch(out, value)
			if err != nil {
				return nil, nil, fail(err)
			}
			out = patched
			changes = append(changes, "applied a JSON patch")
		default:
			return nil, nil, fail(fmt.Errorf("unknown op"))
		}
	}
	return out, changes, nil
}

// checkAttachmentFile refuses what recipe.Validate cannot see without the
// file: only templates live under image/ (Maa loads that directory as
// templates, and the measurement rule pins a template to its crop), and a
// world_map must be a PNG or JPEG that recipe.Loaded.WorldMap decodes.
func checkAttachmentFile(kind, rel string, data []byte) error {
	if kind != recipe.KindImage && strings.HasPrefix(rel, "image/") {
		return fmt.Errorf("only image attachments (templates from crop_template) live under image/; keep a %s under attachments/", kind)
	}
	if kind != recipe.KindWorldMap {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" {
		return fmt.Errorf("a world_map must be a PNG or JPEG image: %v", err)
	}
	if side := recipe.MaxWorldMapSide; cfg.Width > side || cfg.Height > side {
		return fmt.Errorf("a world_map of %dx%d is over %d px a side: crop it to the region the recipe walks", cfg.Width, cfg.Height, side)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// setField replaces one manifest field with the decoded value.
func setField(r *recipe.Recipe, field, value string) error {
	var target any
	switch field {
	case "name":
		target = &r.Name
	case "entry":
		target = &r.Entry
	case "game":
		r.Game = recipe.Game{}
		target = &r.Game
	case "client_size":
		r.ClientSize = nil
		target = &r.ClientSize
	case "avoid":
		r.Avoid = nil
		target = &r.Avoid
	case "entries":
		r.Entries = nil
		target = &r.Entries
	default:
		return fmt.Errorf("set takes one of %s, not %q", strings.Join(settable, ", "), field)
	}
	return strictDecode(value, target)
}

// jsonPatch applies an RFC 6902 document (add, remove, replace, test, move,
// copy) to the recipe's JSON and decodes the result strictly.
func jsonPatch(r *recipe.Recipe, text string) (*recipe.Recipe, error) {
	var ops []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		From  string          `json:"from"`
		Value json.RawMessage `json:"value"`
	}
	if err := strictDecode(text, &ops); err != nil {
		return nil, err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var doc any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	for i, op := range ops {
		var value any
		if len(op.Value) > 0 {
			vd := json.NewDecoder(bytes.NewReader(op.Value))
			vd.UseNumber()
			if err := vd.Decode(&value); err != nil {
				return nil, fmt.Errorf("[%d] value: %w", i, err)
			}
		}
		switch op.Op {
		case "add":
			doc, err = pointerSet(doc, op.Path, value, true)
		case "replace":
			doc, err = pointerSet(doc, op.Path, value, false)
		case "remove":
			doc, _, err = pointerRemove(doc, op.Path)
		case "test":
			var got any
			if got, err = pointerGet(doc, op.Path); err == nil && !equalJSON(got, value) {
				err = fmt.Errorf("test failed at %s", op.Path)
			}
		case "move", "copy":
			var got any
			if op.Op == "move" {
				doc, got, err = pointerRemove(doc, op.From)
			} else {
				got, err = pointerGet(doc, op.From)
			}
			if err == nil {
				doc, err = pointerSet(doc, op.Path, got, true)
			}
		default:
			err = fmt.Errorf("unknown op %q", op.Op)
		}
		if err != nil {
			return nil, fmt.Errorf("[%d] %s %s: %w", i, op.Op, op.Path, err)
		}
	}
	b, err = json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var out recipe.Recipe
	if err := strictDecode(string(b), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	var u, v any
	_ = json.Unmarshal(x, &u)
	_ = json.Unmarshal(y, &v)
	return reflect.DeepEqual(u, v)
}

func pointer(path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("a JSON pointer starts with /")
	}
	parts := strings.Split(path[1:], "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

func pointerGet(doc any, path string) (any, error) {
	parts, err := pointer(path)
	if err != nil {
		return nil, err
	}
	cur := doc
	for _, p := range parts {
		switch c := cur.(type) {
		case map[string]any:
			v, ok := c[p]
			if !ok {
				return nil, fmt.Errorf("no member %q", p)
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(c) {
				return nil, fmt.Errorf("index %q out of range", p)
			}
			cur = c[i]
		default:
			return nil, fmt.Errorf("cannot descend into a scalar at %q", p)
		}
	}
	return cur, nil
}

// pointerSet adds (insert) or replaces the value at path and returns the
// new document root.
func pointerSet(doc any, path string, value any, insert bool) (any, error) {
	parts, err := pointer(path)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return value, nil
	}
	parent, err := pointerGet(doc, "/"+strings.Join(escape(parts[:len(parts)-1]), "/"))
	if len(parts) == 1 {
		parent, err = doc, nil
	}
	if err != nil {
		return nil, err
	}
	last := parts[len(parts)-1]
	switch c := parent.(type) {
	case map[string]any:
		if _, ok := c[last]; !ok && !insert {
			return nil, fmt.Errorf("no member %q to replace", last)
		}
		c[last] = value
		return doc, nil
	case []any:
		var i int
		if last == "-" && insert {
			i = len(c)
		} else if i, err = strconv.Atoi(last); err != nil || i < 0 || i > len(c) || (!insert && i == len(c)) {
			return nil, fmt.Errorf("index %q out of range", last)
		}
		if insert {
			c = slices.Insert(c, i, value)
		} else {
			c[i] = value
		}
		return pointerSet(doc, "/"+strings.Join(escape(parts[:len(parts)-1]), "/"), c, false)
	default:
		return nil, fmt.Errorf("cannot set a member of a scalar")
	}
}

func pointerRemove(doc any, path string) (any, any, error) {
	parts, err := pointer(path)
	if err != nil || len(parts) == 0 {
		return nil, nil, fmt.Errorf("cannot remove the document root")
	}
	parentPath := "/" + strings.Join(escape(parts[:len(parts)-1]), "/")
	parent := doc
	if len(parts) > 1 {
		if parent, err = pointerGet(doc, parentPath); err != nil {
			return nil, nil, err
		}
	}
	last := parts[len(parts)-1]
	switch c := parent.(type) {
	case map[string]any:
		v, ok := c[last]
		if !ok {
			return nil, nil, fmt.Errorf("no member %q", last)
		}
		delete(c, last)
		return doc, v, nil
	case []any:
		i, err := strconv.Atoi(last)
		if err != nil || i < 0 || i >= len(c) {
			return nil, nil, fmt.Errorf("index %q out of range", last)
		}
		v := c[i]
		c = slices.Delete(c, i, i+1)
		doc, err = pointerSet(doc, parentPath, c, false)
		return doc, v, err
	default:
		return nil, nil, fmt.Errorf("cannot remove a member of a scalar")
	}
}

func escape(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~", "~0"), "/", "~1")
	}
	return out
}
