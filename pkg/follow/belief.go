package follow

import "math"

// belief is what the follower knows of its progress: a probability for
// every stretch of the leg's path, step map units long. A single number
// with a window around it served while a fix was always right and always
// near; a belief also holds the cases that are neither. A fix that places
// the actor elsewhere does not move it at once, yet a few that agree do;
// a route that passes by itself puts one position at two progresses; and
// a signal says "at one of these points" without saying which.
//
// Between observations the belief moves along the path with the actor
// (advance) and spreads by what the prediction may be off (spread). An
// observation multiplies it by how well each progress explains what was
// seen (observe), never by less than a floor: no single observation rules
// anything out.
type belief struct {
	from, step float64
	p          []float64
	// carry is spread not applied yet: a blur narrower than a bin is kept
	// until it adds up to one worth doing.
	carry float64
	tmp   []float64
}

// beliefStep is the bin's length in map units of path, the track's sample
// spacing.
const beliefStep = trackStep

func newBelief(from, to float64) *belief {
	n := int(math.Ceil((to-from)/beliefStep)) + 1
	if n < 2 {
		n = 2
	}
	b := &belief{from: from, step: beliefStep, p: make([]float64, n), tmp: make([]float64, n)}
	b.uniform(from, to)
	return b
}

// at is the progress of bin i's centre.
func (b *belief) at(i int) float64 { return b.from + float64(i)*b.step }

func (b *belief) bin(l float64) int {
	i := int(math.Round((l - b.from) / b.step))
	return max(0, min(len(b.p)-1, i))
}

// uniform spreads the belief evenly over the progresses from lo to hi.
func (b *belief) uniform(lo, hi float64) {
	a, z := b.bin(lo), b.bin(hi)
	for i := range b.p {
		b.p[i] = 0
	}
	for i := a; i <= z; i++ {
		b.p[i] = 1 / float64(z-a+1)
	}
	b.carry = 0
}

// around puts the belief at l, sigma wide.
func (b *belief) around(l, sigma float64) {
	sigma = math.Max(sigma, b.step/2)
	for i := range b.p {
		d := (b.at(i) - l) / sigma
		b.p[i] = math.Exp(-d * d / 2)
	}
	b.normalize()
	b.carry = 0
}

func (b *belief) normalize() {
	s := 0.0
	for _, v := range b.p {
		s += v
	}
	if s <= 0 || math.IsNaN(s) {
		for i := range b.p {
			b.p[i] = 1 / float64(len(b.p))
		}
		return
	}
	for i := range b.p {
		b.p[i] /= s
	}
}

// advance moves the belief ds map units along the path (back when ds is
// negative); what would pass the leg's ends stays at them.
func (b *belief) advance(ds float64) {
	if ds == 0 {
		return
	}
	k := ds / b.step
	n := int(math.Floor(k))
	f := k - float64(n)
	last := len(b.p) - 1
	for i := range b.tmp {
		b.tmp[i] = 0
	}
	for i, v := range b.p {
		if v == 0 {
			continue
		}
		b.tmp[max(0, min(last, i+n))] += v * (1 - f)
		b.tmp[max(0, min(last, i+n+1))] += v * f
	}
	b.p, b.tmp = b.tmp, b.p
}

// spread widens the belief by sigma map units (a Gaussian blur).
func (b *belief) spread(sigma float64) {
	b.carry = math.Sqrt(b.carry*b.carry + sigma*sigma)
	s := b.carry / b.step
	if s < 0.5 {
		return
	}
	b.carry = 0
	r := int(math.Ceil(3 * s))
	w := make([]float64, 2*r+1)
	for i := range w {
		d := float64(i-r) / s
		w[i] = math.Exp(-d * d / 2)
	}
	last := len(b.p) - 1
	for i := range b.tmp {
		b.tmp[i] = 0
	}
	for i, v := range b.p {
		if v < 1e-12 {
			continue
		}
		for j, wj := range w {
			b.tmp[max(0, min(last, i+j-r))] += v * wj
		}
	}
	b.p, b.tmp = b.tmp, b.p
	b.normalize()
}

// observe multiplies the belief by like(bin), never by less than floor
// times the best likelihood. Before that a share open of the belief is
// spread evenly from lo to hi, so that a place it had given up on can be
// believed again once a few observations agree on it.
func (b *belief) observe(like func(i int) float64, floor, open, lo, hi float64) {
	if open > 0 {
		a, z := b.bin(lo), b.bin(hi)
		for i := range b.p {
			b.p[i] *= 1 - open
		}
		for i := a; i <= z; i++ {
			b.p[i] += open / float64(z-a+1)
		}
	}
	best := 0.0
	for i := range b.tmp {
		b.tmp[i] = like(i)
		best = math.Max(best, b.tmp[i])
	}
	if best <= 0 {
		return
	}
	for i := range b.p {
		b.p[i] *= math.Max(b.tmp[i], floor*best)
	}
	b.normalize()
}

// mean and sigma are the belief's centre and width; mode its likeliest
// progress.
func (b *belief) mean() float64 {
	m := 0.0
	for i, v := range b.p {
		m += v * b.at(i)
	}
	return m
}

func (b *belief) sigma() float64 {
	m, s := b.mean(), 0.0
	for i, v := range b.p {
		d := b.at(i) - m
		s += v * d * d
	}
	return math.Sqrt(s)
}

func (b *belief) mode() float64 {
	best, at := -1.0, 0
	for i, v := range b.p {
		if v > best {
			best, at = v, i
		}
	}
	return b.at(at)
}

// peakWindow is how far around the likeliest progress the belief counts
// as one peak, in map units.
const peakWindow = 2.0

// peak is the progress to act on: the centre of the belief within
// peakWindow of its likeliest progress. Unlike the mean it never lies
// between two places the actor may be.
func (b *belief) peak() float64 {
	m := b.mode()
	var s, w float64
	for i := b.bin(m - peakWindow); i <= b.bin(m+peakWindow); i++ {
		s, w = s+b.p[i]*b.at(i), w+b.p[i]
	}
	if w <= 0 {
		return m
	}
	return s / w
}
