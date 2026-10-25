package nav

import (
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

type node struct {
	w           recipe.Waypoint
	axis        int
	left, right *node
}
type SpatialIndex struct{ root *node }

func component(p recipe.Point, a int) float64 {
	switch a {
	case 0:
		return p.X
	case 1:
		return p.Y
	default:
		return p.Z
	}
}
func NewSpatialIndex(points []recipe.Waypoint) *SpatialIndex {
	var build func([]recipe.Waypoint, int) *node
	build = func(ws []recipe.Waypoint, depth int) *node {
		if len(ws) == 0 {
			return nil
		}
		axis := depth % 3
		sort.Slice(ws, func(i, j int) bool { return component(ws[i].Point(), axis) < component(ws[j].Point(), axis) })
		m := len(ws) / 2
		return &node{ws[m], axis, build(ws[:m], depth+1), build(ws[m+1:], depth+1)}
	}
	return &SpatialIndex{build(append([]recipe.Waypoint(nil), points...), 0)}
}
func (i *SpatialIndex) Nearest(p recipe.Point, visited map[string]bool) (recipe.Waypoint, bool) {
	return i.NearestInCluster(p, visited, "")
}

// NearestInCluster searches the KD-tree for the nearest unvisited waypoint in a spawn cluster.
func (i *SpatialIndex) NearestInCluster(p recipe.Point, visited map[string]bool, cluster string) (recipe.Waypoint, bool) {
	best := math.Inf(1)
	var result recipe.Waypoint
	found := false
	var visit func(*node)
	visit = func(n *node) {
		if n == nil {
			return
		}
		d := Distance(p, n.w.Point())
		if !visited[n.w.ID] && (cluster == "" || n.w.Cluster == cluster) && (d < best || (d == best && n.w.ID < result.ID)) {
			best = d
			result = n.w
			found = true
		}
		delta := component(p, n.axis) - component(n.w.Point(), n.axis)
		first, second := n.left, n.right
		if delta > 0 {
			first, second = second, first
		}
		visit(first)
		if math.Abs(delta) <= best {
			visit(second)
		}
	}
	visit(i.root)
	return result, found
}

// Waypoints is the target source over a recipe's waypoint list: the nearest
// unvisited waypoint, sticking to its spawn cluster until every spot in the
// cluster has been visited.
type Waypoints struct {
	all     []recipe.Waypoint
	index   *SpatialIndex
	visited map[string]bool
	cluster string
}

func NewWaypoints(ws []recipe.Waypoint) *Waypoints {
	return &Waypoints{all: append([]recipe.Waypoint(nil), ws...), index: NewSpatialIndex(ws), visited: map[string]bool{}}
}

func (w *Waypoints) Name() string { return recipe.TargetWaypoints }

// Locate selects the active waypoint from the fix's position.
func (w *Waypoints) Locate(_ Frame, fix *Fix) (Goal, bool, error) {
	var p recipe.Point
	if fix != nil {
		p = fix.Position
	}
	wp, ok := w.Next(p)
	if !ok {
		return Goal{}, false, nil
	}
	return Goal{ID: wp.ID, Position: wp.Point(), PositionKnown: true}, true, nil
}

// Next returns the nearest unvisited waypoint to p within the active
// cluster, or overall once the cluster is exhausted.
func (w *Waypoints) Next(p recipe.Point) (recipe.Waypoint, bool) {
	var wp recipe.Waypoint
	var ok bool
	if w.cluster != "" {
		wp, ok = w.index.NearestInCluster(p, w.visited, w.cluster)
	}
	if !ok {
		wp, ok = w.index.Nearest(p, w.visited)
	}
	if !ok {
		w.cluster = ""
		return recipe.Waypoint{}, false
	}
	w.cluster = wp.Cluster
	return wp, true
}

// MarkVisited records a declared waypoint as visited.
func (w *Waypoints) MarkVisited(id string) bool {
	for _, wp := range w.all {
		if wp.ID == id {
			w.visited[id] = true
			return true
		}
	}
	return false
}

// Visited lists visited waypoint IDs in recipe order.
func (w *Waypoints) Visited() []string {
	ids := []string{}
	for _, wp := range w.all {
		if w.visited[wp.ID] {
			ids = append(ids, wp.ID)
		}
	}
	return ids
}

func (w *Waypoints) Remaining() int { return len(w.all) - len(w.visited) }
func (w *Waypoints) Len() int       { return len(w.all) }
