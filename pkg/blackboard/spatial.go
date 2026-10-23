package blackboard

import (
	"math"
	"sort"

	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func Distance(a, b recipe.Point) float64 {
	return math.Sqrt((a.X-b.X)*(a.X-b.X) + (a.Y-b.Y)*(a.Y-b.Y) + (a.Z-b.Z)*(a.Z-b.Z))
}
func NormalizeDegrees(v float64) float64 {
	v = math.Mod(v+180, 360)
	if v < 0 {
		v += 360
	}
	return v - 180
}
func DifferentialHeading(a, b recipe.Point) (float64, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	if math.Hypot(dx, dy) < .15 {
		return 0, false
	}
	return math.Atan2(dy, dx) * 180 / math.Pi, true
}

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
