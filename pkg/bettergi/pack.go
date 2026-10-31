package bettergi

import (
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// PackVersion identifies the attachment pack format.
const PackVersion = "aliceloop.attachments/1"

// ManifestFile is the pack's manifest at the directory root.
const ManifestFile = "manifest.json"

// Manifest is manifest.json. Attachments are recipe.Attachment entries a
// compiler copies into a recipe as they are. External names attachments the
// recipe needs but the pack may not carry (the world map image). Files are
// the pack's other files (map description, verbatim BetterGI routes, combat
// macros, the report), pinned by hash like attachments. Routes, ActionNodes
// and Combat are the import's findings, so a compiler can choose runnable
// routes and emit or require the action nodes.
type Manifest struct {
	Version     string              `json:"version"`
	Game        string              `json:"game"`
	Source      Source              `json:"source"`
	Attachments []recipe.Attachment `json:"attachments"`
	External    []ExternalFile      `json:"external"`
	Files       []PackFile          `json:"files"`
	Routes      []RouteEntry        `json:"routes"`
	ActionNodes []ActionNode        `json:"action_nodes"`
	Combat      []CombatEntry       `json:"combat"`
}

// Source records where the pack came from.
type Source struct {
	Tool           string `json:"tool"`
	Scripts        string `json:"scripts"`
	ScriptsCommit  string `json:"scripts_commit,omitempty"`
	ScriptsLicense string `json:"scripts_license"`
	Combat         string `json:"combat,omitempty"`
	Map            string `json:"map,omitempty"`
	FrameVersion   string `json:"frame_version"`
}

// External file statuses.
const (
	Supplied    = "supplied"
	NotSupplied = "not_supplied"
	Ambiguous   = "ambiguous"
)

// ExternalFile is an attachment the pack refers to but never contains:
// Path is the owner's local file, outside the pack, when supplied.
type ExternalFile struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Status     string   `json:"status"`
	Path       string   `json:"path,omitempty"`
	SHA256     string   `json:"sha256,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	Reason     string   `json:"reason"`
}

// Pack file kinds (not recipe attachment kinds).
const (
	FileMapDescription = "map_description"
	FileBetterGIRoute  = "bettergi_route"
	FileCombatMacro    = "combat_macro"
	FileReport         = "report"
)

// PackFile is a non-attachment file of the pack.
type PackFile struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

// Route statuses beyond the gap classes.
const Runnable = "runnable"

// RouteEntry is one BetterGI route file and what the import found.
type RouteEntry struct {
	ID string `json:"id"`
	// Name is info.name; Origin the file's slash path under repo/pathing.
	Name   string `json:"name"`
	Origin string `json:"origin"`
	// Path is the node.Route attachment, Source the verbatim BetterGI file
	// with its frame field; both are empty for an invalid route.
	Path       string `json:"path,omitempty"`
	Source     string `json:"source,omitempty"`
	MapName    string `json:"map_name"`
	BGIVersion string `json:"bgi_version"`
	// Status is "runnable" or the most severe gap class.
	Status  string   `json:"status"`
	Actions []string `json:"actions,omitempty"`
	Steps   []Step   `json:"steps,omitempty"`
	Gaps    []Gap    `json:"gaps,omitempty"`
}

// ActionNode is a recipe node that route waypoints name as their arrival
// action, with the BetterGI action it stands for and whether existing node
// types can build it. Script is the translated combat_script.
type ActionNode struct {
	Name    string  `json:"name"`
	Action  string  `json:"action"`
	Params  string  `json:"params,omitempty"`
	Verdict Verdict `json:"verdict"`
	Script  *Script `json:"script,omitempty"`
	Uses    int     `json:"uses"`
}

// CombatEntry is one combat strategy file.
type CombatEntry struct {
	Name       string   `json:"name"`
	Origin     string   `json:"origin"`
	Path       string   `json:"path,omitempty"`
	Characters []string `json:"characters,omitempty"`
	Verdict    Verdict  `json:"verdict"`
}

// gapRank orders gap classes by severity for a route's status.
var gapRank = map[Class]int{NeedsData: 1, EngineGap: 2, OutOfFrame: 3, Invalid: 4}

func status(gaps []Gap) string {
	worst := Class("")
	for _, g := range gaps {
		if gapRank[g.Class] > gapRank[worst] {
			worst = g.Class
		}
	}
	if worst == "" {
		return Runnable
	}
	return string(worst)
}

// StatusWithout is the route's status if gaps on the given subject were
// closed, e.g. once the minimap localizer's data is supplied.
func (r RouteEntry) StatusWithout(subject string) string {
	var rest []Gap
	for _, g := range r.Gaps {
		if g.Subject != subject {
			rest = append(rest, g)
		}
	}
	return status(rest)
}
