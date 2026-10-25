package blackboard

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/nav"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type WorldState struct {
	Tick               int                `json:"tick"`
	Position           recipe.Point       `json:"position"`
	PositionKnown      bool               `json:"position_known"`
	ActiveWaypoint     *recipe.Waypoint   `json:"active_waypoint,omitempty"`
	RemainingWaypoints int                `json:"remaining_waypoints"`
	DistanceToWaypoint float64            `json:"distance_to_waypoint"`
	ElevationDiffZ     float64            `json:"elevation_diff_z"`
	HeadingKnown       bool               `json:"heading_known"`
	Heading            float64            `json:"heading_deg"`
	AngleErrorDeg      float64            `json:"angle_error_deg"`
	ChiralitySign      float64            `json:"chirality_sign"`
	IsStuck            bool               `json:"is_stuck"`
	Noisy              bool               `json:"noisy"`
	ROIReadings        map[string]string  `json:"roi_readings"`
	TextBlocks         []bridge.TextBlock `json:"text_blocks,omitempty"`
	LastAction         string             `json:"last_action"`
	NextTask           string             `json:"next_task,omitempty"`
	ArrivalRadius      float64            `json:"arrival_radius"`
	// Navigation summarizes the active navigation leg; UI carries a UI
	// navigation goal and its candidate taps while one is being ranked.
	Navigation *nav.Status `json:"navigation,omitempty"`
	UI         *UIState    `json:"ui,omitempty"`
}

// UIState is the context a decider ranks screen text candidates against.
type UIState struct {
	Goal     string   `json:"goal"`
	PlanItem string   `json:"plan_item,omitempty"`
	Path     []string `json:"path,omitempty"`
	// Tapped lists labels already tapped in this stage, most recent last.
	Tapped     []string      `json:"tapped,omitempty"`
	Candidates []UICandidate `json:"candidates"`
}

// UICandidate is one tappable text block, by the choice ID it was offered as.
type UICandidate struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	X    int    `json:"x"`
	Y    int    `json:"y"`
}

// Blackboard stores the observed world state. Navigation conclusions arrive
// from the navigation loop through SetNavigation; motion stillness feeds the
// stuck flag for games without any localizer.
type Blackboard struct {
	mu          sync.RWMutex
	state       WorldState
	nav         recipe.Navigation
	roiBlocks   map[string][]bridge.TextBlock
	navStuck    bool
	motionStuck bool
	still       int
}

func New(n recipe.Navigation) *Blackboard {
	return &Blackboard{nav: n, roiBlocks: map[string][]bridge.TextBlock{}, state: WorldState{ChiralitySign: 1, RemainingWaypoints: len(n.Waypoints), ROIReadings: map[string]string{}, ArrivalRadius: n.ArrivalRadius}}
}
func copyReadings(in map[string]string) map[string]string {
	r := make(map[string]string, len(in))
	for k, v := range in {
		r[k] = v
	}
	return r
}
func (b *Blackboard) Snapshot() WorldState {
	b.mu.RLock()
	defer b.mu.RUnlock()
	s := b.state
	s.ROIReadings = copyReadings(s.ROIReadings)
	s.TextBlocks = append([]bridge.TextBlock(nil), s.TextBlocks...)
	if s.ActiveWaypoint != nil {
		w := *s.ActiveWaypoint
		s.ActiveWaypoint = &w
	}
	if s.Navigation != nil {
		n := *s.Navigation
		s.Navigation = &n
	}
	return s
}
func (b *Blackboard) SetBlocks(byROI map[string][]bridge.TextBlock) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.roiBlocks = make(map[string][]bridge.TextBlock, len(byROI))
	names := make([]string, 0, len(byROI))
	for k := range byROI {
		names = append(names, k)
	}
	sort.Strings(names)
	var all []bridge.TextBlock
	for _, k := range names {
		copied := append([]bridge.TextBlock(nil), byROI[k]...)
		b.roiBlocks[k] = copied
		for _, tb := range copied {
			if strings.TrimSpace(tb.Text) != "" {
				all = append(all, tb)
			}
		}
	}
	b.state.TextBlocks = all
}

// Blocks returns the boxes one ROI found on the last observation.
func (b *Blackboard) Blocks(roi string) []bridge.TextBlock {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]bridge.TextBlock(nil), b.roiBlocks[roi]...)
}
func (b *Blackboard) FindTextBlock(target, roi string) (bridge.TextBlock, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	needle := strings.ToLower(strings.TrimSpace(target))
	if needle == "" {
		return bridge.TextBlock{}, false
	}
	candidates := b.state.TextBlocks
	if roi != "" {
		candidates = b.roiBlocks[roi]
	}
	var best bridge.TextBlock
	found := false
	for _, tb := range candidates {
		if tb.W > 0 && tb.H > 0 && strings.Contains(strings.ToLower(tb.Text), needle) {
			if !found || tb.Confidence > best.Confidence {
				best = tb
				found = true
			}
		}
	}
	return best, found
}

// MovementAction reports whether a choice ID is one of the documented
// navigation movements, which displace the actor.
func MovementAction(id string) bool { return nav.Translates(id) }

// syncStuck exposes the stuck flag as a synthetic observation so recipe
// conditions can guard on it. Callers hold the lock.
func (b *Blackboard) syncStuck() {
	b.state.IsStuck = b.navStuck || b.motionStuck
	if b.state.IsStuck {
		b.state.ROIReadings[recipe.StuckReading] = "stuck"
	} else {
		delete(b.state.ROIReadings, recipe.StuckReading)
	}
}

// ObserveMotion updates stuck detection from a motion ROI. Only stillness
// following a moving choice counts; a static menu after a tap is not an
// obstacle.
func (b *Blackboard) ObserveMotion(moving, still bool) WorldState {
	b.mu.Lock()
	if moving {
		if still {
			b.still++
		} else {
			b.still = 0
		}
		b.motionStuck = b.still >= b.nav.StuckTicks
	}
	b.syncStuck()
	b.mu.Unlock()
	return b.Snapshot()
}

// ClearStuck resets motion stillness and the navigation flag after an
// explicit unstuck response executed; the navigation loop resets its own
// counter.
func (b *Blackboard) ClearStuck() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.still = 0
	b.motionStuck, b.navStuck = false, false
	b.syncStuck()
}

// Observe stores one tick's readings.
func (b *Blackboard) Observe(readings map[string]string, _ time.Time) WorldState {
	b.mu.Lock()
	b.state.Tick++
	b.state.ROIReadings = copyReadings(readings)
	b.state.Noisy = false
	b.syncStuck()
	b.mu.Unlock()
	return b.Snapshot()
}

// SetNavigation stores what the navigation loop concluded on this tick.
func (b *Blackboard) SetNavigation(v nav.View) WorldState {
	b.mu.Lock()
	s := &b.state
	s.Position, s.PositionKnown = v.Position, v.PositionKnown
	s.Heading, s.HeadingKnown = v.Heading, v.HeadingKnown
	if v.Chirality != 0 {
		s.ChiralitySign = v.Chirality
	}
	s.ActiveWaypoint = v.Waypoint
	s.RemainingWaypoints = v.Remaining
	s.DistanceToWaypoint, s.ElevationDiffZ, s.AngleErrorDeg = v.Distance, v.Elevation, v.AngleError
	if v.ArrivalRadius > 0 {
		s.ArrivalRadius = v.ArrivalRadius
	}
	s.Noisy = v.Noisy
	status := v.Status
	s.Navigation = &status
	b.navStuck = v.Stuck
	b.syncStuck()
	b.mu.Unlock()
	return b.Snapshot()
}

// ClearNavigation removes the navigation summary when no leg is active.
func (b *Blackboard) ClearNavigation() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.Navigation = nil
	b.navStuck = false
	b.syncStuck()
}

func (b *Blackboard) SetLastAction(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.LastAction = id
	if strings.HasPrefix(id, "unstuck_") {
		b.still = 0
		b.motionStuck, b.navStuck = false, false
		b.syncStuck()
	}
}
func (b *Blackboard) SetNextTask(id string) { b.mu.Lock(); defer b.mu.Unlock(); b.state.NextTask = id }
func round(v float64) float64               { return math.Round(v*10) / 10 }
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
func BuildTacticalStateJSON(s WorldState) string {
	// Fixed fields and bounded strings keep route size and noisy OCR out of the tactical context.
	readings := map[string]string{}
	for _, k := range []string{"center_prompt", "flight_gauge", "exception"} {
		if v, ok := s.ROIReadings[k]; ok {
			readings[k] = clip(v, 48)
		}
	}
	keys := make([]string, 0, len(s.ROIReadings))
	for k := range s.ROIReadings {
		if _, ok := readings[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(readings) >= 16 {
			break
		}
		readings[clip(k, 32)] = clip(s.ROIReadings[k], 48)
	}
	s.Position = recipe.Point{X: round(s.Position.X), Y: round(s.Position.Y), Z: round(s.Position.Z)}
	m := map[string]any{"tick": s.Tick, "position": s.Position, "remaining_waypoints": s.RemainingWaypoints, "distance_to_waypoint": round(s.DistanceToWaypoint), "elevation_diff_z": round(s.ElevationDiffZ), "heading_known": s.HeadingKnown, "angle_error_deg": round(s.AngleErrorDeg), "is_stuck": s.IsStuck, "roi_readings": readings, "last_action": clip(s.LastAction, 40), "arrival_radius": s.ArrivalRadius}
	if s.NextTask != "" {
		m["next_task"] = clip(s.NextTask, 40)
	}
	if s.ActiveWaypoint != nil {
		w := *s.ActiveWaypoint
		w.ID = clip(w.ID, 40)
		w.Tag = clip(w.Tag, 24)
		w.Cluster = clip(w.Cluster, 24)
		w.X = round(w.X)
		w.Y = round(w.Y)
		w.Z = round(w.Z)
		m["active_waypoint"] = w
	}
	if n := s.Navigation; n != nil {
		status := *n
		status.TargetID = clip(status.TargetID, 40)
		status.PitchErrorDeg = round(status.PitchErrorDeg)
		status.YawPxPerDegree = round(status.YawPxPerDegree)
		m["navigation"] = status
	}
	if u := s.UI; u != nil {
		m["ui"] = compactUI(*u)
	} else if len(s.TextBlocks) > 0 {
		limit := len(s.TextBlocks)
		if limit > 6 {
			limit = 6
		}
		elements := make([]map[string]any, 0, limit)
		for _, tb := range s.TextBlocks[:limit] {
			elements = append(elements, map[string]any{"text": clip(tb.Text, 24), "x": tb.X + tb.W/2, "y": tb.Y + tb.H/2})
		}
		m["ui_elements"] = elements
	}
	data, _ := json.Marshal(m)
	return string(data)
}

// compactUI bounds the UI goal and its candidates for the decider.
func compactUI(u UIState) UIState {
	out := UIState{Goal: clip(u.Goal, 160), PlanItem: clip(u.PlanItem, 80)}
	for i, label := range u.Path {
		if i >= 16 {
			break
		}
		out.Path = append(out.Path, clip(label, 32))
	}
	for i, label := range u.Tapped {
		if i >= 8 {
			break
		}
		out.Tapped = append(out.Tapped, clip(label, 32))
	}
	for i, c := range u.Candidates {
		if i >= 24 {
			break
		}
		out.Candidates = append(out.Candidates, UICandidate{ID: c.ID, Text: clip(c.Text, 32), X: c.X, Y: c.Y})
	}
	return out
}
func (b *Blackboard) BuildTacticalStateJSON() string { return BuildTacticalStateJSON(b.Snapshot()) }
