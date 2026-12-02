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

// far is the panorama's brightness at world bearing th and elevation ph,
// in degrees: value noise on 3° cells, wrapped every Period degrees.
func (s *scene) far(th, ph float64) float64 {
	if s.Flat {
		return 128
	}
	th = math.Mod(th, s.Period)
	if th < 0 {
		th += s.Period
	}
	cells := int(math.Round(s.Period / 3))
	u, v := th/3, (ph+90)/3
	i, j := int(math.Floor(u)), int(math.Floor(v))
	fu, fv := u-float64(i), v-float64(j)
	at := func(a, b int) float64 { return hash01(((a%cells)+cells)%cells, b) }
	top := at(i, j)*(1-fu) + at(i+1, j)*fu
	bot := at(i, j+1)*(1-fu) + at(i+1, j+1)*fu
	return 40 + 170*(top*(1-fv)+bot*fv)
}

// render draws the view of a camera at heading yaw and pitch (degrees).
func (s *scene) render(yaw, pitch float64) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, s.W, s.H))
	f := float64(s.W) / 2 / math.Tan(s.HFOV/2*math.Pi/180)
	r := yaw * math.Pi / 180
	cx, cz := -s.Arm*math.Sin(r), -s.Arm*math.Cos(r)
	rows := make([]float64, s.H)
	for y := range rows {
		rows[y] = math.Atan((float64(s.H)/2-float64(y))/f) * 180 / math.Pi
	}
	pix := img.Pix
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
		for y := 0; y < s.H; y++ {
			ph := pitch + rows[y]
			v := s.far(th*180/math.Pi, ph)
			if !math.IsInf(hit, 1) {
				v = shade + 20*math.Sin(ph/4)
			}
			// the character, fixed in the middle; the HUD bar at the bottom
			if math.Abs(float64(x-s.W/2)) < 30 && y > s.H/2-15 && y < s.H/2+75 {
				v = 230
			}
			if y > s.H-30 && x > s.W/4 && x < 3*s.W/4 {
				v = 15 + float64(x%7)*20
			}
			if s.Noise > 0 {
				v += s.seedNoise.NormFloat64() * s.Noise
			}
			c := uint8(math.Max(0, math.Min(255, v)))
			i := img.PixOffset(x, y)
			pix[i], pix[i+1], pix[i+2], pix[i+3] = c, c, c, 255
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
