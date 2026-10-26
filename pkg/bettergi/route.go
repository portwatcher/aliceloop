package bettergi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"

	"github.com/portwatcher/aliceloop/pkg/bundle"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// Route is the part of a BetterGI pathing file the importer reads
// (PathingTask: info, config, positions). Fields it does not need are not
// decoded; the file itself is kept verbatim beside the converted route.
type Route struct {
	Info      RouteInfo  `json:"info"`
	Config    *Config    `json:"config"`
	Positions []Position `json:"positions"`
}

// RouteInfo is PathingTaskInfo. MapName is nil when the file omits it, which
// BetterGI reads as Teyvat.
type RouteInfo struct {
	Name       string  `json:"name"`
	Type       string  `json:"type"`
	MapName    *string `json:"map_name"`
	BGIVersion string  `json:"bgi_version"`
}

// Config is PathingTaskConfig.
type Config struct {
	RealtimeTriggers map[string]bool `json:"realtime_triggers"`
}

// Position is one BetterGI waypoint. Action is nil when absent and
// ActionParams keeps whatever JSON value the file holds.
type Position struct {
	ID           *int            `json:"id"`
	X            float64         `json:"x"`
	Y            float64         `json:"y"`
	Type         string          `json:"type"`
	MoveMode     string          `json:"move_mode"`
	Action       *string         `json:"action"`
	ActionParams json.RawMessage `json:"action_params"`
}

// WaypointType returns the waypoint type with BetterGI's default (path).
func (p Position) WaypointType() string {
	if p.Type == "" {
		return "path"
	}
	return p.Type
}

// Move returns the move mode with BetterGI's default (walk).
func (p Position) Move() string {
	if p.MoveMode == "" {
		return node.MoveWalk
	}
	return p.MoveMode
}

// ActionName returns the waypoint action, empty for none.
func (p Position) ActionName() string {
	if p.Action == nil {
		return ""
	}
	return *p.Action
}

// Params returns action_params as text: the string itself, or the raw JSON
// of a non-string value, or empty.
func (p Position) Params() string {
	raw := bytes.TrimSpace(p.ActionParams)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// MapName returns info.map_name with BetterGI's default.
func (r Route) MapName() string {
	if r.Info.MapName == nil || *r.Info.MapName == "" {
		return TeyvatMapName
	}
	return *r.Info.MapName
}

// AutoPick reports whether BetterGI's realtime auto-pick trigger is on for
// this route (PathingTaskConfig: on unless the file turns it off).
func (r Route) AutoPick() bool {
	if r.Config == nil || r.Config.RealtimeTriggers == nil {
		return true
	}
	v, ok := r.Config.RealtimeTriggers["AutoPick"]
	return !ok || v
}

var utf8BOM = []byte{0xef, 0xbb, 0xbf}

// ParseRoute decodes a BetterGI pathing file leniently, as BetterGI does.
func ParseRoute(raw []byte) (Route, error) {
	var r Route
	if err := json.Unmarshal(bytes.TrimPrefix(raw, utf8BOM), &r); err != nil {
		return Route{}, err
	}
	return r, nil
}

// FrameKey is the field added to each verbatim BetterGI file.
const FrameKey = "frame"

// WithFrame returns the BetterGI file with a top-level "frame" field naming
// the map description inserted right after the opening brace. Every other
// byte is unchanged, so removing the field gives back the original.
func WithFrame(raw []byte, frame string) ([]byte, error) {
	body := bytes.TrimPrefix(raw, utf8BOM)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, err
	}
	if _, ok := top[FrameKey]; ok {
		return nil, fmt.Errorf("route already has a top-level %q field", FrameKey)
	}
	open := bytes.IndexByte(raw, '{')
	value, err := json.Marshal(frame)
	if err != nil {
		return nil, err
	}
	insert := "\n  \"" + FrameKey + "\": " + string(value)
	if rest := bytes.TrimSpace(raw[open+1:]); len(rest) == 0 || rest[0] != '}' {
		insert += ","
	}
	out := make([]byte, 0, len(raw)+len(insert))
	out = append(out, raw[:open+1]...)
	out = append(out, insert...)
	return append(out, raw[open+1:]...), nil
}

// Step is one part of a route's execution plan: walk a run of path/target
// waypoints (navigate), teleport to a waypoint (teleport), or face one
// (orientation). node.Route keeps every waypoint's coordinates; the plan
// says which a navigate leg visits (TargetSpec.Waypoints) and what must
// happen between legs.
type Step struct {
	Kind      string   `json:"kind"`
	Waypoints []string `json:"waypoints"`
	// Targets are the navigate waypoints BetterGI treats as precise stops
	// (type "target"); the others are pass-through path points.
	Targets []string `json:"targets,omitempty"`
}

// Waypoint plan kinds.
const (
	StepNavigate    = "navigate"
	StepTeleport    = "teleport"
	StepOrientation = "orientation"
)

// Convert builds the node.Route attachment and the execution plan. Frame
// coordinates follow GameToFrame; each waypoint's action is the name of the
// bundle node that would run it (ActionNodeName).
func Convert(id string, r Route, frame string) (node.Route, []Step) {
	out := node.Route{ID: id, Units: FrameUnits, Frame: frame}
	if frame == "" {
		out.Units = "bettergi_game"
	}
	seen := map[string]bool{}
	var steps []Step
	for i, p := range r.Positions {
		wid := waypointID(p, i, seen)
		x, y := p.X, p.Y
		if frame != "" {
			x, y = GameToFrame(p.X, p.Y)
		}
		out.Waypoints = append(out.Waypoints, node.RouteWaypoint{ID: wid, X: x, Y: y, Move: p.Move(), Action: ActionNodeName(p.ActionName(), p.Params())})
		kind := StepNavigate
		switch p.WaypointType() {
		case "teleport":
			kind = StepTeleport
		case "orientation":
			kind = StepOrientation
		}
		if kind == StepNavigate && len(steps) > 0 && steps[len(steps)-1].Kind == StepNavigate {
			steps[len(steps)-1].Waypoints = append(steps[len(steps)-1].Waypoints, wid)
		} else {
			steps = append(steps, Step{Kind: kind, Waypoints: []string{wid}})
		}
		if kind == StepNavigate && p.WaypointType() == "target" {
			steps[len(steps)-1].Targets = append(steps[len(steps)-1].Targets, wid)
		}
	}
	return out, steps
}

func waypointID(p Position, i int, seen map[string]bool) string {
	id := "p" + strconv.Itoa(i+1)
	if p.ID != nil {
		id = "p" + strconv.Itoa(*p.ID)
	}
	if seen[id] {
		id += "-" + strconv.Itoa(i+1)
	}
	seen[id] = true
	return id
}

// ActionNodeName names the bundle node that runs a BetterGI action on
// arrival: BetterGI.<action>, plus a digest of action_params when there are
// any, so waypoints with the same action and parameters share one node.
func ActionNodeName(action, params string) string {
	if action == "" {
		return ""
	}
	name := "BetterGI." + action
	if !validNodeName(name) {
		name = "BetterGI.action." + bundle.Hash([]byte(action))[:12]
	}
	if params != "" {
		name += "." + bundle.Hash([]byte(params))[:8]
	}
	return name
}

// nodeName is bundle's node and attachment id rule.
var nodeName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,96}$`)

func validNodeName(s string) bool { return nodeName.MatchString(s) }
