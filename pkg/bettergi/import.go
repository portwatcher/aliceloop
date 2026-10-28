package bettergi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// Options are the importer's local inputs. Nothing is downloaded.
type Options struct {
	// Scripts is a bettergi-scripts-list checkout (routes under
	// repo/pathing, strategies under repo/combat).
	Scripts string
	// Map is an optional directory holding the owner's BetterGI map image.
	Map string
	// Combat overrides the strategy directory (default Scripts/repo/combat).
	Combat string
	// Out is the pack directory; it must not exist or be empty.
	Out string
}

// Import converts the checkout into an attachment pack in o.Out, writes
// import-report.md, and validates the result.
func Import(o Options) (*Manifest, error) {
	pathing := filepath.Join(o.Scripts, "repo", "pathing")
	if fi, err := os.Stat(pathing); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a bettergi-scripts-list checkout: no repo/pathing directory", o.Scripts)
	}
	if err := emptyDir(o.Out); err != nil {
		return nil, err
	}
	combatDir := o.Combat
	if combatDir == "" {
		combatDir = filepath.Join(o.Scripts, "repo", "combat")
	}
	w := &writer{dir: o.Out, names: map[string]bool{}, nodes: map[string]*ActionNode{}}
	m := &w.m
	m.Version, m.Game = PackVersion, "genshin"
	m.Source = Source{Tool: "bettergi", Scripts: abs(o.Scripts), ScriptsCommit: gitHead(o.Scripts), ScriptsLicense: licenseOf(o.Scripts), FrameVersion: FrameSourceVersion}
	if o.Map != "" {
		m.Source.Map = abs(o.Map)
	}
	image, features, err := discoverMap(o.Map)
	if err != nil {
		return nil, err
	}
	m.External = append(m.External, image)
	frame, err := json.MarshalIndent(TeyvatFrame(), "", "  ")
	if err != nil {
		return nil, err
	}
	if err := w.attach(TeyvatFrameID, recipe.KindMapFrame, "map/"+TeyvatFrameID+".json", frame, "BetterGI TeyvatMap.cs "+FrameSourceVersion); err != nil {
		return nil, err
	}
	if err := w.writeJSON("map.json", FileMapDescription, teyvatDescription(image, features)); err != nil {
		return nil, err
	}
	if err := w.routes(pathing); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(combatDir); err == nil && fi.IsDir() {
		m.Source.Combat = abs(combatDir)
		if err := w.combat(combatDir); err != nil {
			return nil, err
		}
	} else if o.Combat != "" {
		return nil, fmt.Errorf("combat directory %s: not found", o.Combat)
	}
	names := make([]string, 0, len(w.nodes))
	for n := range w.nodes {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m.ActionNodes = append(m.ActionNodes, *w.nodes[n])
	}
	if err := w.write(ReportFile, FileReport, []byte(Report(m))); err != nil {
		return nil, err
	}
	if err := w.writeJSON(ManifestFile, "", m); err != nil {
		return nil, err
	}
	return Validate(o.Out)
}

// ReportFile is the import report at the pack root.
const ReportFile = "import-report.md"

type writer struct {
	dir   string
	m     Manifest
	names map[string]bool // lower-cased pack paths in use
	nodes map[string]*ActionNode
}

func (w *writer) write(rel, kind string, data []byte) error {
	p := filepath.Join(w.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return err
	}
	w.names[strings.ToLower(rel)] = true
	if kind != "" {
		w.m.Files = append(w.m.Files, PackFile{Path: rel, Kind: kind, SHA256: recipe.Hash(data)})
	}
	return nil
}

func (w *writer) writeJSON(rel, kind string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return w.write(rel, kind, append(data, '\n'))
}

func (w *writer) attach(id, kind, rel string, data []byte, source string) error {
	data = append(data, '\n')
	if err := w.write(rel, "", data); err != nil {
		return err
	}
	w.m.Attachments = append(w.m.Attachments, recipe.Attachment{ID: id, Kind: kind, Path: rel, SHA256: recipe.Hash(data), Source: source})
	return nil
}

// unique returns dir/base+ext, adding a suffix when the path (compared
// case-insensitively, as on Windows) is taken.
func (w *writer) unique(dir, base, suffix, ext string) string {
	p := dir + "/" + base + ext
	if w.names[strings.ToLower(p)] {
		p = dir + "/" + base + "~" + suffix + ext
	}
	w.names[strings.ToLower(p)] = true
	return p
}

func (w *writer) routes(pathing string) error {
	var files []string
	err := filepath.WalkDir(pathing, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".json") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	for _, f := range files {
		rel, err := filepath.Rel(pathing, f)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		e, err := w.route(filepath.ToSlash(rel), raw)
		if err != nil {
			return err
		}
		w.m.Routes = append(w.m.Routes, e)
	}
	return nil
}

func (w *writer) route(origin string, raw []byte) (RouteEntry, error) {
	id := "bgi." + recipe.Hash([]byte(origin))[:16]
	e := RouteEntry{ID: id, Origin: origin, Name: strings.TrimSuffix(path.Base(origin), path.Ext(origin))}
	invalid := func(reason string) (RouteEntry, error) {
		e.Gaps, e.Status = []Gap{{Invalid, "file", reason}}, string(Invalid)
		return e, nil
	}
	r, err := ParseRoute(raw)
	if err != nil {
		return invalid("not a BetterGI route: " + err.Error())
	}
	if r.Info.Name != "" {
		e.Name = r.Info.Name
	}
	e.MapName, e.BGIVersion = r.MapName(), r.Info.BGIVersion
	gaps := frameGaps(r)
	inFrame := len(gaps) == 0
	frameID := ""
	if inFrame {
		frameID = TeyvatFrameID
		if v := LocalizerVerdict(); v.Class != Mapped {
			gaps = append(gaps, Gap{v.Class, "localizer minimap", v.Reason})
		}
	}
	converted, steps := Convert(id, r, frameID)
	if err := converted.Validate(); err != nil && !errors.Is(err, node.ErrNotImplemented) {
		return invalid(err.Error())
	}
	withFrame, err := WithFrame(raw, "map.json")
	if err != nil {
		return invalid(err.Error())
	}
	gaps = append(gaps, w.waypointGaps(r)...)
	if r.AutoPick() {
		gaps = append(gaps, Gap{autoPickVerdict.Class, "auto_pick", autoPickVerdict.Reason})
	}
	e.Steps, e.Gaps, e.Status = steps, gaps, status(gaps)
	for _, p := range r.Positions {
		if a := p.ActionName(); a != "" && !contains(e.Actions, a) {
			e.Actions = append(e.Actions, a)
		}
	}
	e.Source = "bettergi/pathing/" + origin
	if err := w.write(e.Source, FileBetterGIRoute, withFrame); err != nil {
		return e, err
	}
	data, err := json.MarshalIndent(converted, "", "  ")
	if err != nil {
		return e, err
	}
	e.Path = w.unique("routes", fileName(e.Name, id), id[4:12], ".json")
	return e, w.attach(id, recipe.KindRoute, e.Path, data, "BetterGI route "+origin)
}

// frameGaps flags routes outside the Teyvat frame: another map, or a
// bgi_version newer than the BetterGI source the frame was read from.
func frameGaps(r Route) []Gap {
	var gaps []Gap
	if r.MapName() != TeyvatMapName {
		gaps = append(gaps, Gap{OutOfFrame, "map_name " + r.MapName(), "the pack's frame covers only BetterGI's Teyvat map"})
	}
	switch c, ok := compareVersions(r.Info.BGIVersion, FrameSourceVersion); {
	case !ok:
		gaps = append(gaps, Gap{OutOfFrame, "bgi_version " + r.Info.BGIVersion, "unreadable bgi_version: frame coverage unknown"})
	case c > 0:
		gaps = append(gaps, Gap{OutOfFrame, "bgi_version " + r.Info.BGIVersion, "newer than BetterGI " + FrameSourceVersion + ", whose map constants the frame uses"})
	}
	return gaps
}

// waypointGaps classifies each distinct waypoint type, move mode and action
// of a route, registering every action node.
func (w *writer) waypointGaps(r Route) []Gap {
	var gaps []Gap
	seen := map[string]bool{}
	add := func(subject string, v Verdict) {
		if seen[subject] {
			return
		}
		seen[subject] = true
		if v.Class != Mapped {
			gaps = append(gaps, Gap{v.Class, subject, v.Reason})
		}
	}
	for _, p := range r.Positions {
		add("type "+p.WaypointType(), WaypointTypeVerdict(p.WaypointType()))
		add("move_mode "+p.Move(), MoveModeVerdict(p.Move()))
		action, params := p.ActionName(), p.Params()
		if action == "" {
			continue
		}
		name := ActionNodeName(action, params)
		n := w.nodes[name]
		if n == nil {
			v, script := ActionVerdict(action, params)
			n = &ActionNode{Name: name, Action: action, Params: params, Verdict: v, Script: script}
			w.nodes[name] = n
		}
		n.Uses++
		subject := "action " + action
		if params != "" {
			subject += "(" + params + ")"
		}
		add(subject, n.Verdict)
	}
	return gaps
}

func (w *writer) combat(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, d := range entries {
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if d.IsDir() || ext != ".txt" && ext != ".json" {
			continue
		}
		name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		e := CombatEntry{Name: name, Origin: d.Name()}
		if ext == ".json" {
			e.Verdict = Verdict{EngineGap, "", "JSON combat strategies (JsonCombatStrategyParser) are not translated"}
			w.m.Combat = append(w.m.Combat, e)
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, d.Name()))
		if err != nil {
			return err
		}
		s := ParseScript(string(raw), false)
		s.Name, s.Source = name, d.Name()
		e.Verdict = ScriptVerdict(s)
		for _, c := range s.Characters {
			e.Characters = append(e.Characters, c.Name)
		}
		e.Path = w.unique("combat", fileName(name, "strategy"), recipe.Hash(raw)[:8], ".json")
		if err := w.writeJSON(e.Path, FileCombatMacro, s); err != nil {
			return err
		}
		w.m.Combat = append(w.m.Combat, e)
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func abs(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return filepath.ToSlash(a)
	}
	return filepath.ToSlash(p)
}

func emptyDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("an output directory is required")
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("output directory %s is not empty", dir)
	}
	return nil
}
