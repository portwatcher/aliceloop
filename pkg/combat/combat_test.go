package combat

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

// testSpec is a small client: name top centre, marker anywhere above the
// HUD, the HP bar and three skills: a heal under 40 %, a slotted strike
// and a basic attack.
func testSpec() Spec {
	return Spec{
		ClientSize: [2]int{400, 300},
		Name:       Box{150, 5, 100, 10}, NameColor: Color{Lo: [3]uint8{200, 150, 0}, Hi: [3]uint8{255, 230, 110}}, NameMin: 50,
		Marker: []Box{{0, 20, 400, 200}}, MarkerColor: Color{Lo: [3]uint8{210, 35, 60}, Hi: [3]uint8{255, 72, 165}}, MarkerMin: 6,
		HP: Box{100, 250, 100, 2}, HPColor: Color{Lo: [3]uint8{180, 0, 0}, Hi: [3]uint8{255, 90, 120}},
		Skills: []Skill{
			{Name: "potion", Key: "X", HPBelow: 0.4, NoTarget: true, IntervalMS: 3000},
			{Name: "strike", Key: "E", Slot: &Box{300, 270, 20, 20}, ReadyMin: 100},
			{Name: "basic", Key: "LMB", IntervalMS: 400},
		},
	}
}

// world draws what the fighter would see: an enemy at a bearing from the
// camera's yaw, its name while selected, the health bar and the strike's
// icon, dark while it cools down.
type world struct {
	yaw, bearing float64 // degrees
	selected     bool
	enemyHP      float64
	far          bool
	hp           float64
	strikeReady  time.Time
}

func (w *world) frame(now time.Time) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	put := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetRGBA(x, y, c)
			}
		}
	}
	if w.selected && w.enemyHP > 0 {
		put(160, 6, 200, 12, color.RGBA{230, 190, 40, 255})
		focal := 200 / math.Tan(75*math.Pi/360)
		off := w.bearing - w.yaw
		if math.Abs(off) < 37 {
			x := 200 + int(focal*math.Tan(off*math.Pi/180))
			put(x-4, 100, x+4, 102, color.RGBA{240, 64, 90, 255})
		}
	}
	put(100, 250, 100+int(100*w.hp), 252, color.RGBA{230, 30, 60, 255})
	b := uint8(40)
	if !now.Before(w.strikeReady) {
		b = 200
	}
	put(300, 270, 320, 290, color.RGBA{b, b / 2, b / 3, 255})
	return img
}

func TestMeasureReadsTheScreen(t *testing.T) {
	s := testSpec()
	w := &world{yaw: 0, bearing: 10, selected: true, enemyHP: 1, hp: 0.6}
	now := time.Unix(100, 0)
	f := s.Measure(w.frame(now))
	if !f.Target || !f.Marker || math.Abs(f.HP-0.6) > 0.02 || !f.Ready[1] || !f.Ready[2] {
		t.Fatalf("%+v", f)
	}
	focal := 200 / math.Tan(75*math.Pi/360)
	if want := 200 + focal*math.Tan(10*math.Pi/180); math.Abs(f.MarkerX-want) > 1.5 {
		t.Fatalf("marker at %.1f, want %.1f", f.MarkerX, want)
	}
	w.strikeReady = now.Add(time.Second)
	if f := s.Measure(w.frame(now)); f.Ready[1] {
		t.Fatal("a dark icon reads ready")
	}
	// a frame twice the client's size scales the boxes
	big := image.NewRGBA(image.Rect(0, 0, 800, 600))
	small := w.frame(now.Add(2 * time.Second))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			big.SetRGBA(x, y, small.RGBAAt(x/2, y/2))
		}
	}
	if f := s.Measure(big); !f.Target || math.Abs(f.HP-0.6) > 0.02 || math.Abs(f.MarkerX/2-200-focal*math.Tan(10*math.Pi/180)) > 1.5 {
		t.Fatalf("scaled: %+v", f)
	}
}

// fight plays the world against the fighter in simulated time: frames
// every 100 ms, ticks every 10 ms, a mouse that turns 5 px a degree.
type fight struct {
	t       *testing.T
	w       *world
	f       *Fighter
	now     time.Time
	presses []press
	walked  time.Duration
}

type press struct {
	at  time.Time
	key string
}

func newFight(t *testing.T, w *world) *fight {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5})
	if err != nil {
		t.Fatal(err)
	}
	return &fight{t: t, w: w, f: f, now: time.Unix(1000, 0)}
}

// run plays until done or limit; hit is what a press does to the world.
func (g *fight) run(limit time.Duration, hit func(key string)) Decision {
	s := testSpec()
	end := g.now.Add(limit)
	var last Decision
	for i := 0; g.now.Before(end); i++ {
		if i%10 == 0 {
			g.f.OnFrame(s.Measure(g.w.frame(g.now)), Checks{Far: g.w.far}, g.now)
		}
		last = g.f.Tick(g.now)
		g.w.yaw += float64(last.DX) / 5
		if last.Forward { // a second's walk closes in
			if g.walked += 10 * time.Millisecond; g.walked >= time.Second {
				g.w.far = false
			}
		}
		if last.Press != "" {
			g.presses = append(g.presses, press{g.now, last.Press})
			hit(last.Press)
		}
		if last.Done {
			return last
		}
		g.now = g.now.Add(10 * time.Millisecond)
	}
	return last
}

func TestFighterFacesClosesInUsesReadySkillsAndEnds(t *testing.T) {
	w := &world{yaw: 0, bearing: 25, selected: true, enemyHP: 1, hp: 1, far: true}
	g := newFight(t, w)
	var killed time.Time
	d := g.run(30*time.Second, func(key string) {
		switch key {
		case "E":
			w.enemyHP -= 0.2
			w.strikeReady = g.now.Add(2 * time.Second)
		case "LMB":
			w.enemyHP -= 0.05
		}
		if w.enemyHP <= 0 && w.selected {
			w.selected, killed = false, g.now
		}
	})
	if !d.Done || d.Err != nil {
		t.Fatalf("not done: %+v", d)
	}
	// faced the enemy and closed in before attacking
	if g.walked < time.Second || math.Abs(w.bearing-w.yaw) > 4 {
		t.Fatalf("aim off by %.1f degrees", w.bearing-w.yaw)
	}
	for i := 1; i < len(g.presses); i++ {
		if gap := g.presses[i].at.Sub(g.presses[i-1].at); gap < 250*time.Millisecond {
			t.Fatalf("two presses %v apart", gap)
		}
	}
	strikes := 0
	for _, p := range g.presses {
		if p.key == "E" {
			strikes++
		}
		if p.key == "TAB" && p.at.Before(killed) {
			t.Fatal("selected while a target was up")
		}
	}
	if strikes < 2 {
		t.Fatalf("the strike was used %d times: %+v", strikes, g.presses)
	}
}

func TestFighterWaitsForTheStrikeAndAttacksMeanwhile(t *testing.T) {
	w := &world{bearing: 0, selected: true, enemyHP: 100, hp: 1}
	g := newFight(t, w)
	g.run(5*time.Second, func(key string) {
		if key == "E" {
			w.strikeReady = g.now.Add(2 * time.Second)
		}
	})
	var keys []string
	for _, p := range g.presses {
		keys = append(keys, p.key)
	}
	if len(keys) < 8 || keys[0] != "E" {
		t.Fatalf("%v", keys)
	}
	e := 0
	for _, k := range keys {
		if k == "E" {
			e++
		}
	}
	if e < 2 || e > 3 { // ready at 0 s, about 2 s and 4 s, once its icon shows the cooldown
		t.Fatalf("strikes %d in 5 s: %v", e, keys)
	}
}

func TestFighterDrinksWhenLowAndSelectsOnlyWhileHit(t *testing.T) {
	w := &world{bearing: 0, selected: false, hp: 0.3}
	g := newFight(t, w)
	// regenerating, nothing selected, not hit: a potion, no Tab, then the end
	d := g.run(10*time.Second, func(key string) {
		if key == "X" {
			w.hp = 0.8
		}
	})
	if !d.Done || len(g.presses) == 0 || g.presses[0].key != "X" {
		t.Fatalf("%+v %+v", d, g.presses)
	}
	tabs := 0
	for _, p := range g.presses[1:] {
		if p.key == "X" {
			t.Fatal("drank again at 80 %")
		}
		if p.key == "TAB" {
			tabs++
		}
	}
	if tabs > 1 { // one look for an enemy when the fight starts, none while regenerating
		t.Fatalf("Tab %d times while nothing hit", tabs)
	}
	// hit with nothing selected: Tab
	w2 := &world{bearing: 0, hp: 1}
	g2 := newFight(t, w2)
	g2.run(300*time.Millisecond, func(string) {})
	w2.hp = 0.9
	g2.run(2*time.Second, func(key string) {
		if key == "TAB" {
			w2.selected, w2.enemyHP = true, 1
		}
	})
	found := false
	for _, p := range g2.presses {
		found = found || p.key == "TAB"
	}
	if !found {
		t.Fatalf("no Tab while hit: %+v", g2.presses)
	}
}

// A boss shows no enemy-coloured name and no overhead bar: a recipe node
// says it is selected, and the fighter walks in on its heading when far.
func TestFighterFightsABossByTheRecipesNode(t *testing.T) {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, WalkBlind: true})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{hp: 1} // nothing the spec's colours see
	now := time.Unix(1000, 0)
	s := testSpec()
	f.OnFrame(s.Measure(w.frame(now)), Checks{Target: true, TargetRead: true, Far: true}, now)
	if d := f.Tick(now); !d.Forward || d.Press != "" || !d.Status.Target {
		t.Fatalf("far boss: %+v", d)
	}
	now = now.Add(500 * time.Millisecond)
	f.OnFrame(s.Measure(w.frame(now)), Checks{Target: true, TargetRead: true}, now)
	if d := f.Tick(now); d.Forward || d.Press == "" {
		t.Fatalf("boss in reach: %+v", d)
	}
}

// The character's own bar is the enemy bar's colour at the screen's centre:
// an ignore box keeps the camera from facing it.
func TestMeasureIgnoresTheCharactersOwnBar(t *testing.T) {
	s := testSpec()
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for x := 190; x < 210; x++ {
		img.SetRGBA(x, 150, color.RGBA{240, 49, 76, 255})
	}
	if f := s.Measure(img); !f.Marker {
		t.Fatal("no marker without an ignore box")
	}
	s.Ignore = []Box{{180, 140, 40, 20}}
	if f := s.Measure(img); f.Marker {
		t.Fatalf("faced its own bar: %+v", f)
	}
}

// In reach and faced, the fighter circles the target: one side for
// StrafeMS, then the other, and the other at once when a hit lands.
func TestFighterCirclesTheTargetAndTurnsAsideWhenHit(t *testing.T) {
	f, err := New(testSpec(), Params{YawPxPerDeg: 5, StrafeLeft: "A", StrafeRight: "D", StrafeMS: 2000})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{bearing: 0, selected: true, enemyHP: 1, hp: 1}
	s := testSpec()
	now := time.Unix(1000, 0)
	at := func(ms int, hp float64) Decision {
		w.hp = hp
		t := now.Add(time.Duration(ms) * time.Millisecond)
		f.OnFrame(s.Measure(w.frame(t)), Checks{}, t)
		return f.Tick(t)
	}
	if d := at(0, 1); d.Strafe != "A" {
		t.Fatalf("start: %+v", d)
	}
	if d := at(1000, 1); d.Strafe != "A" {
		t.Fatalf("1 s: %+v", d)
	}
	if d := at(2100, 1); d.Strafe != "D" {
		t.Fatalf("2.1 s: %+v", d)
	}
	if d := at(2600, 0.8); d.Strafe != "A" {
		t.Fatalf("hit at 2.6 s: %+v", d)
	}
	w.far = true
	f.OnFrame(s.Measure(w.frame(now.Add(3*time.Second))), Checks{Far: true}, now.Add(3*time.Second))
	if d := f.Tick(now.Add(3 * time.Second)); d.Strafe != "" || !d.Forward {
		t.Fatalf("far: %+v", d)
	}
}

// A danger zone holding its colour reads as danger.
func TestMeasureSeesADangerZone(t *testing.T) {
	s := testSpec()
	s.Danger = []Zone{{Name: "ground", Box: Box{150, 200, 100, 40}, Color: Color{Lo: [3]uint8{200, 0, 0}, Hi: [3]uint8{255, 80, 80}}, Min: 50}}
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	if f := s.Measure(img); f.Danger {
		t.Fatal("danger on a black frame")
	}
	for y := 210; y < 220; y++ {
		for x := 160; x < 180; x++ {
			img.SetRGBA(x, y, color.RGBA{230, 30, 30, 255})
		}
	}
	if f := s.Measure(img); !f.Danger || f.DangerPixels[0] != 200 {
		t.Fatalf("%+v", f)
	}
}
