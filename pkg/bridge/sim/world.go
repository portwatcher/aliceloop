package sim

import (
	"context"
	"fmt"
	"image"
	"slices"
	"sync"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"golang.org/x/image/font"
)

// World is a simulated game under perturbations, for the benchmark: a
// target driver that records what it did.
type World interface {
	bridge.TargetDriver
	// Record is what the world did so far.
	Record() Record
	// Reached says whether the world is at its goal: the menu teleported
	// without a trap tapped, every patrol waypoint collected.
	Reached() bool
}

// Record is what a world did: the scorer reads it besides the engine's own
// report, so a run the engine calls passed but that tapped a trap or never
// reached the goal still fails.
type Record struct {
	Frames      int      `json:"frames"`
	StaleFrames int      `json:"stale_frames,omitempty"`
	Taps        int      `json:"taps,omitempty"`
	IgnoredTaps int      `json:"ignored_taps,omitempty"`
	Visits      []string `json:"visits,omitempty"`
	Page        string   `json:"page,omitempty"`
	Traps       []string `json:"traps,omitempty"`
	Popups      int      `json:"popups,omitempty"`
	Transitions int      `json:"transitions,omitempty"`
	Drifted     []string `json:"drifted,omitempty"`
	Removed     []string `json:"removed,omitempty"`
	Collected   int      `json:"collected,omitempty"`
	Waypoints   int      `json:"waypoints,omitempty"`
	Jumps       int      `json:"jumps,omitempty"`
	Collisions  int      `json:"collisions,omitempty"`
	Dropouts    int      `json:"dropouts,omitempty"`
	Obstacles   []string `json:"obstacles,omitempty"`
}

// FaceFunc loads a face with Chinese glyphs at a size; nil keeps the
// bitmap font, which only the simulator's own OCR reads.
type FaceFunc func(size float64) (font.Face, error)

// Base font sizes: the menu's labels (the dry run's) and the patrol HUD.
const (
	MenuFontSize = 20
	HUDFontSize  = 22
)

// Pages the perturbations add to the menu.
const (
	popupPage     = "popup"
	confirmedPage = "confirmed"
	goalPage      = "teleported"
)

// MenuWorld is GenshinMenu under a perturbation set.
type MenuWorld struct {
	*Menu
	mu          sync.Mutex
	seed        uint64
	transitions *Transitions
	popups      *Popups
	repeat      repeater
	loading     int
	entered     map[string]int
	rec         Record
}

// NewMenuWorld builds GenshinMenu with p drawn from seed: labels removed,
// reworded and moved, the scale and the rendering set, and face loaded at
// the font size that results.
func NewMenuWorld(p Perturbations, seed uint64, face FaceFunc) (*MenuWorld, error) {
	if err := p.Validate(WorldMenu); err != nil {
		return nil, err
	}
	m := GenshinMenu()
	w := &MenuWorld{Menu: m, seed: seed, transitions: p.Transitions, popups: p.Popups, entered: map[string]int{}}
	if r := p.Remove; r != nil {
		for _, l := range r.Labels {
			i, err := m.label(l)
			if err != nil {
				return nil, fmt.Errorf("remove: %w", err)
			}
			m.Pages[l.Page] = slices.Delete(m.Pages[l.Page], i, i+1)
			w.rec.Removed = append(w.rec.Removed, l.String())
		}
	}
	if d := p.Drift; d != nil {
		if err := w.drift(d); err != nil {
			return nil, err
		}
	}
	if j := p.Jitter; j != nil {
		r := stream(seed, "jitter")
		for _, page := range sortedPages(m.Pages) {
			for i := range m.Pages[page] {
				b := &m.Pages[page][i]
				b.X = min(max(b.X+r.IntN(2*j.PX+1)-j.PX, 0), 600)
				b.Y = min(max(b.Y+r.IntN(2*j.PX+1)-j.PX, 0), 330)
			}
		}
	}
	size := float64(MenuFontSize)
	if r := p.Render; r != nil {
		if r.FontSize > 0 {
			size = r.FontSize
		}
		m.Contrast = r.Contrast
	}
	if s := p.Scale; s != nil {
		m.Scale = s.Factor
		size *= s.Factor
	}
	if face != nil {
		f, err := face(size)
		if err != nil {
			return nil, err
		}
		m.Face = f
	}
	if p.Latency != nil {
		w.repeat.every = p.Latency.Frames
	}
	m.Pages[confirmedPage] = []MenuButton{{Text: "已确认", X: 280, Y: 160}}
	return w, nil
}

// label is the index of a label on its page.
func (m *Menu) label(l LabelRef) (int, error) {
	i := slices.IndexFunc(m.Pages[l.Page], func(b MenuButton) bool { return b.Text == l.Text })
	if i < 0 {
		return 0, fmt.Errorf("no label %s", l)
	}
	return i, nil
}

func (w *MenuWorld) drift(d *Drift) error {
	m := w.Menu
	r := stream(w.seed, "drift")
	reword := func(page string, i int) {
		b := &m.Pages[page][i]
		was := b.Text
		b.Text = driftVariant(b.Text, r)
		w.rec.Drifted = append(w.rec.Drifted, fmt.Sprintf("%s/%s → %s", page, was, b.Text))
	}
	for _, l := range d.Labels {
		i, err := m.label(l)
		if err != nil {
			return fmt.Errorf("drift: %w", err)
		}
		reword(l.Page, i)
	}
	if d.Rate > 0 {
		for _, page := range sortedPages(m.Pages) {
			// Both draws are made on every page, so one page's outcome
			// does not shift the next page's.
			hit, pick := r.Float64() < d.Rate, r.IntN(1<<30)
			if hit && len(m.Pages[page]) > 0 {
				reword(page, pick%len(m.Pages[page]))
			}
		}
	}
	return nil
}

// Screencap serves the latency's stale frame, a transition's loading
// frame, or the page.
func (w *MenuWorld) Screencap(ctx context.Context) (image.Image, []byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	w.rec.Frames++
	if img, b, ok := w.repeat.cached(); ok {
		w.rec.StaleFrames++
		return img, b, nil
	}
	var img image.Image
	var b []byte
	var err error
	if w.loading > 0 {
		w.loading--
		labels := []MenuButton{{Text: "加载中", X: 280, Y: 300}}
		if w.transitions.Blank {
			labels = nil
		}
		img, b, err = w.Menu.capture(ctx, labels)
	} else {
		img, b, err = w.Menu.Screencap(ctx)
	}
	if err == nil {
		w.repeat.store(img, b)
	}
	return img, b, err
}

// Tap is lost during a transition; a tap that changes the page may raise
// a popup over the page entered and starts a transition.
func (w *MenuWorld) Tap(ctx context.Context, x, y int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	w.rec.Taps++
	if w.loading > 0 {
		w.rec.IgnoredTaps++
		return nil
	}
	before := w.Menu.current()
	if err := w.Menu.Tap(ctx, x, y); err != nil {
		return err
	}
	after := w.Menu.current()
	if after == before {
		return nil
	}
	w.entered[after]++
	if w.popups != nil && before != popupPage && w.Menu.navigable(after) &&
		unit(w.seed, "popups", after, w.entered[after]) < w.popups.Rate {
		w.Menu.cover(after)
		w.rec.Popups++
	}
	if w.transitions != nil {
		w.loading = w.transitions.Frames
		w.rec.Transitions++
	}
	return nil
}

// Record is what the world did.
func (w *MenuWorld) Record() Record {
	w.mu.Lock()
	r := w.rec
	w.mu.Unlock()
	r.Drifted, r.Removed = slices.Clone(r.Drifted), slices.Clone(r.Removed)
	r.Visits, _ = w.Menu.Visits()
	r.Traps = w.Menu.Traps()
	r.Page = w.Menu.current()
	return r
}

// Reached is the teleport without a trap.
func (w *MenuWorld) Reached() bool {
	return w.Menu.current() == goalPage && len(w.Menu.Traps()) == 0
}

func (m *Menu) current() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Page
}

// navigable says whether a page has a link: a dialog over a dead end
// would only hide where the run ended.
func (m *Menu) navigable(page string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.Pages[page], func(b MenuButton) bool { return b.To != "" })
}

// cover shows the popup over page, which was just entered.
func (m *Menu) cover(page string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Pages[popupPage] = []MenuButton{{Text: "提示", X: 290, Y: 90}, {Text: "活动公告已更新", X: 230, Y: 140},
		{Text: "关闭", X: 200, Y: 230, To: page}, {Text: "确认", X: 380, Y: 230, To: confirmedPage, Trap: true}}
	m.Page = popupPage
	m.visits[len(m.visits)-1] = popupPage
}

// capture draws labels instead of the current page.
func (m *Menu) capture(ctx context.Context, labels []MenuButton) (image.Image, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.check(ctx); err != nil {
		return nil, nil, err
	}
	f := m.render(labels)
	b, err := f.encode()
	return f, b, err
}

// repeater serves each stored frame every more times before asking for a
// new one.
type repeater struct {
	every, left int
	img         image.Image
	png         []byte
}

func (r *repeater) cached() (image.Image, []byte, bool) {
	if r.img == nil || r.left == 0 {
		return nil, nil, false
	}
	r.left--
	return r.img, r.png, true
}

func (r *repeater) store(img image.Image, png []byte) {
	if r.every > 0 {
		r.img, r.png, r.left = img, png, r.every
	}
}
