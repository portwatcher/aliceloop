package selfcal

import (
	"context"
	"image"
	"math"
	"math/rand"
	"sync"
	"time"
)

// scene is a third-person view to calibrate in: a panorama far away,
// pillars near the character that the orbiting camera sees with parallax,
// the character in the middle and a HUD bar, both fixed on the screen.
type scene struct {
	W, H      int
	HFOV      float64 // degrees
	Arm       float64 // camera behind the character, world units
	Pillars   [][3]float64
	Period    float64 // the panorama repeats every Period degrees (360: never)
	Flat      bool    // no texture at all
	Noise     float64 // per-frame pixel noise, 0–255
	seedNoise *rand.Rand
}

func newScene() *scene {
	return &scene{W: 480, H: 270, HFOV: 75, Arm: 7, Period: 360, Noise: 3, seedNoise: rand.New(rand.NewSource(7)),
		Pillars: [][3]float64{{5, 9, 1}, {-8, 6, 1.2}, {10, -4, 0.8}, {-3, -11, 1.5}, {14, 14, 2}, {-15, -2, 1}}}
}

// hash01 is a repeatable pseudo-random value of a grid cell.
func hash01(i, j int) float64 {
	h := uint32(i*374761393 + j*668265263)
	h = (h ^ (h >> 13)) * 1274126177
	return float64(h&0xffff) / 65535
}

// render draws the view of a camera at heading yaw and pitch (degrees).
func (s *scene) render(yaw, pitch float64) image.Image {
	img := image.NewGray(image.Rect(0, 0, s.W, s.H))
	f := float64(s.W) / 2 / math.Tan(s.HFOV/2*math.Pi/180)
	r := yaw * math.Pi / 180
	cx, cz := -s.Arm*math.Sin(r), -s.Arm*math.Cos(r)
	rows := make([]float64, s.H)
	rowJ := make([]int, s.H)
	rowFV := make([]float64, s.H)
	for y := range rows {
		ph := pitch + math.Atan((float64(s.H)/2-float64(y))/f)*180/math.Pi
		rows[y] = ph
		v := (ph + 90) / 3
		j := int(math.Floor(v))
		rowJ[y] = j
		rowFV[y] = v - float64(j)
	}
	cells := int(math.Round(s.Period / 3))
	var rng uint64
	if s.Noise > 0 {
		rng = s.seedNoise.Uint64() | 1
	}
	pix := img.Pix
	stride := img.Stride
	halfW, halfH := s.W/2, s.H/2
	hudY, hudX0, hudX1 := s.H-30, s.W/4, 3*s.W/4
	for x := 0; x < s.W; x++ {
		off := math.Atan((float64(x) - float64(s.W)/2) / f)
		th := r + off
		dx, dz := math.Sin(th), math.Cos(th)
		// the nearest pillar on this column
		hit, shade := math.Inf(1), 0.0
		for k, p := range s.Pillars {
			if s.Flat {
				break
			}
			ox, oz := cx-p[0], cz-p[1]
			b := ox*dx + oz*dz
			c := ox*ox + oz*oz - p[2]*p[2]
			disc := b*b - c
			if disc < 0 {
				continue
			}
			t := -b - math.Sqrt(disc)
			if t > 0.1 && t < hit {
				hx, hz := cx+t*dx-p[0], cz+t*dz-p[1]
				ang := math.Atan2(hz, hx)
				hit = t
				shade = 60 + 30*float64(k%3) + 50*math.Floor(math.Mod(ang*6/math.Pi+12, 2))
			}
		}
		var i0, i1 int
		var fu float64
		hasHit := !math.IsInf(hit, 1)
		if !s.Flat && !hasHit {
			thDeg := math.Mod(th*180/math.Pi, s.Period)
			if thDeg < 0 {
				thDeg += s.Period
			}
			u := thDeg / 3
			i := int(math.Floor(u))
			fu = u - float64(i)
			i0 = ((i % cells) + cells) % cells
			i1 = (i0 + 1) % cells
		}
		inCharX := x > halfW-30 && x < halfW+30
		inHudX := x > hudX0 && x < hudX1
		hudVal := 15 + float64(x%7)*20
		for y := 0; y < s.H; y++ {
			var v float64
			switch {
			case y > hudY && inHudX:
				v = hudVal
			case inCharX && y > halfH-15 && y < halfH+75:
				v = 230
			case s.Flat:
				v = 128
			case hasHit:
				v = shade + 20*math.Sin(rows[y]/4)
			default:
				j, fv := rowJ[y], rowFV[y]
				top := hash01(i0, j)*(1-fu) + hash01(i1, j)*fu
				bot := hash01(i0, j+1)*(1-fu) + hash01(i1, j+1)*fu
				v = 40 + 170*(top*(1-fv)+bot*fv)
			}
			if s.Noise > 0 {
				// sum of three uniform [-1, 1] draws: mean 0, variance 1
				var sum float64
				for n := 0; n < 3; n++ {
					rng ^= rng >> 12
					rng ^= rng << 25
					rng ^= rng >> 27
					u := float64((rng*2685821657736338717)>>40)/float64(1<<24)*2 - 1
					sum += u
				}
				v += sum * s.Noise
			}
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			pix[y*stride+x] = uint8(v)
		}
	}
	return img
}

// mask is the character's and the HUD's boxes in the scene's coordinates.
func (s *scene) size() image.Point { return image.Pt(s.W, s.H) }

func (s *scene) mask() []image.Rectangle {
	return []image.Rectangle{
		image.Rect(s.W/2-34, s.H/2-19, s.W/2+34, s.H/2+79),
		image.Rect(s.W/4-4, s.H-34, 3*s.W/4+4, s.H),
	}
}

// game is the scene driven by the mouse: Gain mouse pixels a degree of
// yaw, PitchGain of pitch (Invert: positive dy looks up), the pitch
// stopping at ±60°, frames lagging the moves by Lag. Accel, when set,
// makes a move's degrees grow with its size (the pointer's acceleration).
type game struct {
	s                *scene
	Gain, PitchGain  float64
	Invert           bool
	Lag              time.Duration
	Accel            float64
	mu               sync.Mutex
	yaw, pitch       float64
	history          []pose
	captures, movesN int
}

type pose struct {
	at         time.Time
	yaw, pitch float64
}

func (g *game) Move(_ context.Context, dx, dy int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	mul := 1.0
	if g.Accel > 0 {
		mul = 1 + g.Accel*math.Abs(float64(dx))
	}
	g.yaw += float64(dx) / g.Gain * mul
	sign := 1.0
	if g.Invert {
		sign = -1
	}
	// positive dy looks down: the pitch falls
	g.pitch = math.Max(-60, math.Min(60, g.pitch-sign*float64(dy)/g.PitchGain))
	g.history = append(g.history, pose{time.Now(), g.yaw, g.pitch})
	g.movesN++
	return nil
}

func (g *game) Capture(context.Context) (image.Image, error) {
	g.mu.Lock()
	yaw, pitch := g.yaw, g.pitch
	cut := time.Now().Add(-g.Lag)
	for i := len(g.history) - 1; i >= 0; i-- {
		if !g.history[i].at.After(cut) {
			yaw, pitch = g.history[i].yaw, g.history[i].pitch
			break
		}
		if i == 0 {
			yaw, pitch = 0, 0
		}
	}
	g.captures++
	g.mu.Unlock()
	return g.s.render(yaw, pitch), nil
}

func (g *game) heading() float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.yaw
}
