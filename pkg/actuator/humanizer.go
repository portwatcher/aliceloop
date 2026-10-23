package actuator

import (
	"math"
	"math/rand"
	"sync"
	"time"
)

type Point struct{ X, Y float64 }
type Humanizer struct {
	mu  sync.Mutex
	rng *rand.Rand
}

func NewHumanizer(seed int64) *Humanizer { return &Humanizer{rng: rand.New(rand.NewSource(seed))} }
func Bezier(p0, p1, p2, p3 Point, t float64) Point {
	u := 1 - t
	return Point{u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X, u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y}
}
func (h *Humanizer) Curve(start, end Point, n int) []Point {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n < 2 {
		n = 2
	}
	dx, dy := end.X-start.X, end.Y-start.Y
	offset1 := .1 + h.rng.Float64()*.15
	offset2 := .1 + h.rng.Float64()*.15
	if h.rng.Intn(2) == 0 {
		offset1 = -offset1
	}
	if h.rng.Intn(2) == 0 {
		offset2 = -offset2
	}
	p1 := Point{start.X + dx/3 - dy*offset1, start.Y + dy/3 + dx*offset1}
	p2 := Point{start.X + 2*dx/3 - dy*offset2, start.Y + 2*dy/3 + dx*offset2}
	ps := make([]Point, n)
	for i := range ps {
		ps[i] = Bezier(start, p1, p2, end, float64(i)/float64(n-1))
	}
	return ps
}
func (h *Humanizer) Click(x, y int) (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	noise := func() int { return int(math.Round(math.Max(-3, math.Min(3, h.rng.NormFloat64())))) }
	return x + noise(), y + noise()
}
func (h *Humanizer) Duration(ms int) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Duration(float64(ms) * (1 + (h.rng.Float64()*2-1)*.08) * float64(time.Millisecond))
}
