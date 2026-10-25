package blackboard

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge"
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
}
type Blackboard struct {
	mu            sync.RWMutex
	state         WorldState
	nav           recipe.Navigation
	index         *SpatialIndex
	visited       map[string]bool
	roiBlocks     map[string][]bridge.TextBlock
	activeCluster string
	lastTime      time.Time
	rejected      *recipe.Point
	stuck         int
	maxSpeed      float64
}

func New(nav recipe.Navigation, maxSpeed float64) *Blackboard {
	return &Blackboard{nav: nav, index: NewSpatialIndex(nav.Waypoints), visited: map[string]bool{}, roiBlocks: map[string][]bridge.TextBlock{}, maxSpeed: maxSpeed, state: WorldState{ChiralitySign: 1, RemainingWaypoints: len(nav.Waypoints), ROIReadings: map[string]string{}, ArrivalRadius: nav.ArrivalRadius}}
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
func movement(id string) bool {
	return id == "move_forward_probe" || id == "turn_left" || id == "turn_right"
}

// MovementAction reports whether a choice ID is one of the documented
// coordinate-navigation movements.
func MovementAction(id string) bool { return movement(id) }

// syncStuckReading exposes the stuck flag as a synthetic observation so recipe
// conditions can guard on it. Callers hold the lock.
func (b *Blackboard) syncStuckReading() {
	if b.state.IsStuck {
		b.state.ROIReadings[recipe.StuckReading] = "stuck"
	} else {
		delete(b.state.ROIReadings, recipe.StuckReading)
	}
}

// ObserveMotion updates stuck detection from a motion ROI when no coordinate
// HUD exists. Only stillness following a moving choice counts; a static menu
// after a tap is not an obstacle.
func (b *Blackboard) ObserveMotion(moving, still bool) WorldState {
	b.mu.Lock()
	if moving {
		if still {
			b.stuck++
		} else {
			b.stuck = 0
		}
		b.state.IsStuck = b.stuck >= b.nav.StuckTicks
	}
	b.syncStuckReading()
	b.mu.Unlock()
	return b.Snapshot()
}

// ClearStuck resets the detector after an explicit unstuck response executed.
func (b *Blackboard) ClearStuck() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stuck = 0
	b.state.IsStuck = false
	b.syncStuckReading()
}

// Observe updates heading only following a forward probe; strafes must not rotate the camera estimate.
func (b *Blackboard) Observe(p *recipe.Point, readings map[string]string, now time.Time) WorldState {
	b.mu.Lock()
	s := &b.state
	s.Tick++
	s.ROIReadings = copyReadings(readings)
	s.Noisy = false
	if p != nil {
		accept := true
		jumped := false
		dt := now.Sub(b.lastTime).Seconds()
		if dt <= 0 {
			dt = .001
		}
		if s.PositionKnown && Distance(*p, s.Position) > b.maxSpeed*dt {
			// A second consistent reading accepts a genuine teleport; isolated spikes cannot alter heading.
			accept = b.rejected != nil && Distance(*p, *b.rejected) <= b.maxSpeed*dt
			jumped = accept
			if !accept {
				q := *p
				b.rejected = &q
				s.Noisy = true
			}
		}
		if accept {
			if jumped {
				s.HeadingKnown = false
				s.IsStuck = false
				b.stuck = 0
			}
			if s.PositionKnown && !jumped {
				dist := Distance(*p, s.Position)
				oldError := s.AngleErrorDeg
				if movement(s.LastAction) {
					if h, ok := DifferentialHeading(s.Position, *p); ok {
						s.Heading = h
						s.HeadingKnown = true
					}
					if dist < b.nav.StuckThresholdDist {
						b.stuck++
					} else {
						b.stuck = 0
					}
					s.IsStuck = b.stuck >= b.nav.StuckTicks
				}
				if s.ActiveWaypoint != nil && s.HeadingKnown && strings.HasPrefix(s.LastAction, "turn_") && dist >= .15 && s.DistanceToWaypoint > b.nav.ArrivalRadius && Distance(*p, s.ActiveWaypoint.Point()) > b.nav.ArrivalRadius {
					next := NormalizeDegrees(math.Atan2(s.ActiveWaypoint.Y-p.Y, s.ActiveWaypoint.X-p.X)*180/math.Pi-s.Heading) * s.ChiralitySign
					if math.Abs(next) > math.Abs(oldError)+5 && math.Abs(oldError) > 20 && math.Abs(oldError) < 150 {
						s.ChiralitySign *= -1
					}
				}
			}
			s.Position = *p
			s.PositionKnown = true
			b.lastTime = now
			b.rejected = nil
		}
	}
	b.selectWaypoint()
	b.syncStuckReading()
	b.mu.Unlock()
	return b.Snapshot()
}
func (b *Blackboard) selectWaypoint() {
	s := &b.state
	s.RemainingWaypoints = len(b.nav.Waypoints) - len(b.visited)
	var w recipe.Waypoint
	var ok bool
	if b.activeCluster != "" {
		w, ok = b.index.NearestInCluster(s.Position, b.visited, b.activeCluster)
	}
	if !ok {
		w, ok = b.index.Nearest(s.Position, b.visited)
	}
	if !ok {
		b.activeCluster = ""
		s.ActiveWaypoint = nil
		s.DistanceToWaypoint = 0
		s.ElevationDiffZ = 0
		s.AngleErrorDeg = 0
		return
	}
	b.activeCluster = w.Cluster
	s.ActiveWaypoint = &w
	s.DistanceToWaypoint = Distance(s.Position, w.Point())
	s.ElevationDiffZ = w.Z - s.Position.Z
	if s.HeadingKnown {
		s.AngleErrorDeg = NormalizeDegrees(math.Atan2(w.Y-s.Position.Y, w.X-s.Position.X)*180/math.Pi-s.Heading) * s.ChiralitySign
	}
}
func (b *Blackboard) SetLastAction(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state.LastAction = id
	if strings.HasPrefix(id, "unstuck_") {
		b.stuck = 0
		b.state.IsStuck = false
		b.syncStuckReading()
	}
}
func (b *Blackboard) SetNextTask(id string) { b.mu.Lock(); defer b.mu.Unlock(); b.state.NextTask = id }
func (b *Blackboard) MarkVisited(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.nav.Waypoints {
		if w.ID == id {
			b.visited[id] = true
			break
		}
	}
	b.selectWaypoint()
}
func (b *Blackboard) Visited() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ids := []string{}
	for _, w := range b.nav.Waypoints {
		if b.visited[w.ID] {
			ids = append(ids, w.ID)
		}
	}
	return ids
}
func round(v float64) float64 { return math.Round(v*10) / 10 }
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
	if len(s.TextBlocks) > 0 {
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
func (b *Blackboard) BuildTacticalStateJSON() string { return BuildTacticalStateJSON(b.Snapshot()) }
