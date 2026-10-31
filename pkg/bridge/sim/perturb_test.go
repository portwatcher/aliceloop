package sim

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// tapLabel taps the middle of a label of the current page, as drawn.
func tapLabel(t *testing.T, w *MenuWorld, text string) {
	t.Helper()
	m := w.Menu
	m.mu.Lock()
	var at []int
	for _, b := range m.Pages[m.Page] {
		if b.Text == text {
			x, y := m.at(b.X, b.Y)
			box := textBox(m.Face, b.Text, x, y)
			at = []int{box.X + box.W/2, box.Y + box.H/2}
		}
	}
	page := m.Page
	m.mu.Unlock()
	if at == nil {
		t.Fatalf("no %s on %s", text, page)
	}
	if err := w.Tap(context.Background(), at[0], at[1]); err != nil {
		t.Fatal(err)
	}
}

func connected(t *testing.T, w World) World {
	t.Helper()
	if err := w.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return w
}

// walk captures and taps through the chain, returning every frame's PNG.
func walk(t *testing.T, w *MenuWorld) [][]byte {
	t.Helper()
	connected(t, w)
	var frames [][]byte
	shot := func() {
		_, b, err := w.Screencap(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, b)
	}
	for _, label := range []string{"角色", "圣遗物"} {
		shot()
		tapLabel(t, w, label)
		shot()
		shot()
	}
	return frames
}

func everything() Perturbations {
	return Perturbations{Drift: &Drift{Rate: 0.5}, Jitter: &Jitter{PX: 12}, Transitions: &Transitions{Frames: 1},
		Popups: &Popups{Rate: 0.5}, Latency: &Latency{Frames: 1}, Render: &Render{Contrast: 0.5}}
}

func TestPerturbationsAreDeterministicPerSeed(t *testing.T) {
	a, err := NewMenuWorld(everything(), 7, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewMenuWorld(everything(), 7, nil)
	fa, fb := walk(t, a), walk(t, b)
	for i := range fa {
		if !bytes.Equal(fa[i], fb[i]) {
			t.Fatalf("frame %d differs between two worlds of seed 7", i)
		}
	}
	if ra, rb := fmt.Sprint(a.Record()), fmt.Sprint(b.Record()); ra != rb {
		t.Fatalf("records differ:\n%s\n%s", ra, rb)
	}
}

func TestPerturbationsDifferAcrossSeeds(t *testing.T) {
	layout := func(seed uint64) string {
		w, err := NewMenuWorld(Perturbations{Drift: &Drift{Rate: 0.5}, Jitter: &Jitter{PX: 12}}, seed, nil)
		if err != nil {
			t.Fatal(err)
		}
		var s strings.Builder
		for _, page := range sortedPages(w.Pages) {
			fmt.Fprintln(&s, page, w.Pages[page])
		}
		return s.String()
	}
	seen := map[string]bool{}
	for seed := range uint64(5) {
		seen[layout(seed)] = true
	}
	if len(seen) < 5 {
		t.Fatalf("5 seeds gave %d layouts", len(seen))
	}
	// Jitter's draws do not depend on whether drift is on.
	plain, _ := NewMenuWorld(Perturbations{Jitter: &Jitter{PX: 12}}, 3, nil)
	drifted, _ := NewMenuWorld(Perturbations{Jitter: &Jitter{PX: 12}, Drift: &Drift{Rate: 1}}, 3, nil)
	for page, labels := range plain.Pages {
		for i, b := range labels {
			if d := drifted.Pages[page][i]; d.X != b.X || d.Y != b.Y {
				t.Fatalf("%s/%s moved to %d,%d with drift, %d,%d without", page, b.Text, d.X, d.Y, b.X, b.Y)
			}
		}
	}
	if len(drifted.Record().Drifted) != len(drifted.Pages)-1 {
		t.Fatalf("rate 1 drifted %v", drifted.Record().Drifted)
	}
}

func TestPopupConfirmIsATrap(t *testing.T) {
	w, err := NewMenuWorld(Perturbations{Popups: &Popups{Rate: 1}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	connected(t, w)
	tapLabel(t, w, "角色")
	if w.current() != popupPage {
		t.Fatalf("on %s, want the popup", w.current())
	}
	tapLabel(t, w, "关闭")
	if w.current() != "character" {
		t.Fatalf("关闭 led to %s", w.current())
	}
	tapLabel(t, w, "圣遗物")
	tapLabel(t, w, "确认")
	r := w.Record()
	if !slices.Equal(r.Traps, []string{"确认"}) || r.Page != confirmedPage || r.Popups != 2 || w.Reached() {
		t.Fatalf("record %+v", r)
	}
	if !slices.Equal(r.Visits, []string{"main", "popup", "character", "popup", "confirmed"}) {
		t.Fatalf("visits %v", r.Visits)
	}
}

func TestTransitionsAndLatency(t *testing.T) {
	w, err := NewMenuWorld(Perturbations{Transitions: &Transitions{Frames: 2}, Latency: &Latency{Frames: 1}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	connected(t, w)
	ctx := context.Background()
	text := func() string {
		img, _, err := w.Screencap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s, _, _ := w.RecognizeROI(ctx, img, [4]float64{0, 0, 1, 1}, "")
		return s
	}
	if got := text(); !strings.Contains(got, "派蒙菜单") {
		t.Fatalf("first frame %q", got)
	}
	tapLabel(t, w, "角色")
	tapLabel(t, w, "返回") // lost: the transition is on
	var seen []string
	for range 6 {
		seen = append(seen, strings.Fields(text())[0])
	}
	// The stale main frame, two loading frames each served twice, then the
	// character page.
	if want := []string{"派蒙菜单", "加载中", "加载中", "加载中", "加载中", "桑多涅"}; !slices.Equal(seen, want) {
		t.Fatalf("frames %v, want %v", seen, want)
	}
	if r := w.Record(); r.IgnoredTaps != 1 || r.StaleFrames != 3 || r.Transitions != 1 || r.Frames != 7 {
		t.Fatalf("record %+v", r)
	}
}

func TestRemovedAndUnknownLabels(t *testing.T) {
	w, err := NewMenuWorld(Perturbations{Remove: &Remove{Labels: []LabelRef{{Page: "recommend", Text: "来源"}}}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.label(LabelRef{Page: "recommend", Text: "来源"}); err == nil {
		t.Fatal("来源 still on recommend")
	}
	if _, err := NewMenuWorld(Perturbations{Drift: &Drift{Labels: []LabelRef{{Page: "main", Text: "商城"}}}}, 1, nil); err == nil {
		t.Fatal("an unknown label drifted")
	}
	if _, err := NewMenuWorld(Perturbations{Obstacles: &Obstacles{Count: 1}}, 1, nil); err == nil {
		t.Fatal("the menu took obstacles")
	}
	if _, err := NewPatrolWorld(Perturbations{Popups: &Popups{Rate: 1}}, 1, nil); err == nil {
		t.Fatal("the patrol took popups")
	}
}

func TestScaleRendersTheClientLarger(t *testing.T) {
	w, err := NewMenuWorld(Perturbations{Scale: &Scale{Factor: 2}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	connected(t, w)
	img, _, err := w.Screencap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 1280 || b.Dy() != 720 {
		t.Fatalf("frame %v", b)
	}
	tapLabel(t, w, "角色")
	if w.current() != "character" {
		t.Fatalf("on %s", w.current())
	}
}

func TestPatrolObstaclesBlockUntilAJump(t *testing.T) {
	p := Perturbations{Obstacles: &Obstacles{Count: 2}, Slip: &Slip{Max: 0.3}, Dropouts: &Dropouts{Rate: 0.5}}
	a, err := NewPatrolWorld(p, 11, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewPatrolWorld(p, 11, nil)
	c, _ := NewPatrolWorld(p, 12, nil)
	if fmt.Sprint(a.Record().Obstacles) != fmt.Sprint(b.Record().Obstacles) || fmt.Sprint(a.Record().Obstacles) == fmt.Sprint(c.Record().Obstacles) {
		t.Fatalf("obstacles %v %v %v", a.Record().Obstacles, b.Record().Obstacles, c.Record().Obstacles)
	}
	ctx := context.Background()
	for _, w := range []*PatrolWorld{a, b} {
		connected(t, w)
		for range 20 {
			if _, _, err := w.Screencap(ctx); err != nil {
				t.Fatal(err)
			}
			w.KeyHold(ctx, "W", 400)
			if w.blocked {
				w.KeyTap(ctx, "SPACE")
			}
		}
	}
	ra, rb := a.Record(), b.Record()
	if fmt.Sprint(ra) != fmt.Sprint(rb) || a.Position != b.Position {
		t.Fatalf("same seed, different walks:\n%+v %v\n%+v %v", ra, a.Position, rb, b.Position)
	}
	// Heading 0 walks along X: the obstacles on the first leg block it.
	onFirstLeg := 0
	for _, o := range a.obstacles {
		if o.at.Y == 0 && o.at.X < a.Position.X {
			onFirstLeg++
		}
	}
	if ra.Jumps != onFirstLeg || ra.Dropouts == 0 || ra.Dropouts == ra.Frames || a.Position.X >= 20*400*.02 {
		t.Fatalf("record %+v at %v (slip must shorten the walk), %d obstacles passed", ra, a.Position, onFirstLeg)
	}
}
