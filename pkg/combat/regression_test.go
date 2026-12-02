package combat

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"
)

// slottedSpec has a potion, three learned skill slots and the two mouse
// buttons, as the AION 2 recipe does.
func slottedSpec() Spec {
	s := testSpec()
	s.Skills = []Skill{
		{Name: "potion", Key: "X", Slot: &Box{280, 270, 10, 10}, HPBelow: 0.4, NoTarget: true, IntervalMS: 3000},
		{Name: "skill_e", Key: "E", Slot: &Box{300, 270, 20, 20}},
		{Name: "skill_2", Key: "R", Slot: &Box{320, 270, 20, 20}},
		{Name: "skill_3", Key: "T", Slot: &Box{340, 270, 20, 20}},
		{Name: "left", Key: "LMB", IntervalMS: 500},
		{Name: "right", Key: "RMB", IntervalMS: 500},
	}
	return s
}

// feed plays frames every 150 ms and ticks every 10 ms for d, counting
// presses and forward ticks; frame gives the features and checks at a
// time.
func feed(f *Fighter, d time.Duration, frame func(ms int) (Features, Checks)) (map[string]int, int, Decision) {
	t0 := time.Unix(100, 0)
	n, fwd := map[string]int{}, 0
	var last Decision
	for ms := 0; ms < int(d/time.Millisecond); ms += 10 {
		now := t0.Add(time.Duration(ms) * time.Millisecond)
		if ms%150 == 0 {
			ft, c := frame(ms)
			f.OnFrame(ft, c, now)
		}
		last = f.Tick(now)
		if last.Press != "" {
			n[last.Press]++
		}
		if last.Forward {
			fwd++
		}
		if last.Done {
			break
		}
	}
	return n, fwd, last
}

func enemyAhead(bright ...float64) Features {
	return Features{Target: true, Marker: true, MarkerX: 200, HP: 0.9, Bright: append([]float64{50}, append(bright, 0, 0)...),
		Width: 400, Height: 300}
}

// Icons that never darken (a wrong key, a wrong box) once took every
// press slot: E 27, R 27, T 26, LMB 0, RMB 0 in 20 s. They are tried a
// couple of times, then only now and then, and named in the status.
func TestSkillsThatNeverDarkenDoNotStarveTheBasicAttacks(t *testing.T) {
	f, err := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	if err != nil {
		t.Fatal(err)
	}
	n, _, last := feed(f, 20*time.Second, func(int) (Features, Checks) { return enemyAhead(46, 46, 46), Checks{} })
	for _, k := range []string{"E", "R", "T"} {
		if n[k] > 2+20/5+1 {
			t.Errorf("%s pressed %d times in 20 s", k, n[k])
		}
	}
	if n["LMB"] < 15 || n["RMB"] < 15 {
		t.Errorf("basic attacks starved: %v", n)
	}
	if got := strings.Join(last.Status.Unconfirmed, ","); got != "skill_e,skill_2,skill_3" {
		t.Errorf("unconfirmed %q", got)
	}
}

// A slot whose press darkens it is confirmed and used on its cooldown,
// not merely probed.
func TestASkillThatDarkensIsConfirmed(t *testing.T) {
	f, err := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	if err != nil {
		t.Fatal(err)
	}
	var coolTill int
	t0 := time.Unix(100, 0)
	n := map[string]int{}
	for ms := 0; ms < 20000; ms += 10 {
		now := t0.Add(time.Duration(ms) * time.Millisecond)
		if ms%150 == 0 {
			e := 180.0
			if ms < coolTill {
				e = 40
			}
			f.OnFrame(enemyAhead(e, 46, 46), Checks{}, now)
		}
		if d := f.Tick(now); d.Press != "" {
			n[d.Press]++
			if d.Press == "E" {
				coolTill = ms + 2000
			}
		}
	}
	if n["E"] < 7 {
		t.Fatalf("E on a 2 s cooldown pressed %d times in 20 s: %v", n["E"], n)
	}
	if u := f.unconfirmed(); len(u) != 2 || u[0] != "skill_2" {
		t.Fatalf("unconfirmed %v", u)
	}
}

// A fight that starts while a skill cools down still learns it: the ready
// level is the brightest the icon has looked, not its brightness at the
// first press.
func TestTheReadyLevelIsTheBrightestSeen(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{})
	st.ft.Bright[0] = 40 // cooling as the fight starts
	if d := st.at(0); d.Press != "E" {
		t.Fatalf("first: %+v", d)
	}
	st.ft.Bright[0] = 180 // ready
	st.at(3000)
	for d := st.at(3500); d.Press != "E"; d = st.at(int(st.now.Sub(time.Unix(1000, 0))/time.Millisecond) + 100) {
		if st.now.Sub(time.Unix(1000, 0)) > 6*time.Second {
			t.Fatal("E never pressed once ready")
		}
	}
	st.ft.Bright[0] = 45 // its press darkened it
	st.at(int(st.now.Sub(time.Unix(1000, 0))/time.Millisecond) + 200)
	if st.f.ready(0) {
		t.Fatal("a slot darkened after its press still reads ready")
	}
}

// An unwanted target that does not hit the character is not attacked and
// not walked at: once 5.1 s of forward and E/R/T went at one. The fight
// hands the character back.
func TestAnUnwantedTargetIsNotFought(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	n, fwd, last := feed(f, 20*time.Second, func(ms int) (Features, Checks) {
		return enemyAhead(46, 46, 46), Checks{Unwanted: true, Far: ms < 5000}
	})
	for _, k := range []string{"E", "R", "T", "LMB", "RMB"} {
		if n[k] > 0 {
			t.Errorf("pressed %s %d times at an unwanted target", k, n[k])
		}
	}
	if fwd > 0 || !last.Done || !errors.Is(last.Err, ErrNoFight) || !last.Status.Unwanted {
		t.Fatalf("forward %d ticks, end %+v", fwd, last)
	}
}

// Hit while an unwanted target is selected, the fighter fights back.
func TestAnUnwantedTargetThatHitsIsFought(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	n, _, _ := feed(f, 5*time.Second, func(ms int) (Features, Checks) {
		ft := enemyAhead(46, 46, 46)
		ft.HP = 0.9 - float64(ms)/15000 // falling
		return ft, Checks{Unwanted: true}
	})
	if n["LMB"]+n["RMB"] == 0 {
		t.Fatalf("no basic attack while hit: %v", n)
	}
}

// A defence presses nothing until something hits; with no hit it ends at
// once, successfully.
func TestADefenceWaitsForAHit(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2, WaitHitMS: 1500})
	n, _, last := feed(f, 5*time.Second, func(int) (Features, Checks) {
		return Features{HP: 0.7, Bright: make([]float64, 6), Width: 400, Height: 300}, Checks{} // regenerating, nothing selected
	})
	if len(n) != 0 || !last.Done || last.Err != nil || !last.Status.Waiting {
		t.Fatalf("no hit: presses %v, end %+v", n, last)
	}
	f, _ = New(slottedSpec(), Params{YawPxPerDeg: 7.2, WaitHitMS: 1500})
	n, _, _ = feed(f, 3*time.Second, func(ms int) (Features, Checks) {
		return Features{HP: 0.7 - float64(ms)/20000, Bright: make([]float64, 6), Width: 400, Height: 300}, Checks{}
	})
	if n["TAB"] == 0 {
		t.Fatalf("hit with nothing selected, no Tab: %v", n)
	}
}

// When frames stop coming (a slow recognition, a stalled capture), no key
// is pressed on the last one: a dialogue may have opened since.
func TestNoPressOnAStaleFrame(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	t0 := time.Unix(100, 0)
	f.OnFrame(enemyAhead(46, 46, 46), Checks{}, t0)
	for ms := 600; ms < 1400; ms += 10 {
		if d := f.Tick(t0.Add(time.Duration(ms) * time.Millisecond)); d.Press != "" {
			t.Fatalf("pressed %s %d ms after the last frame", d.Press, ms)
		}
	}
}

// Two enemies' bars are two marks: the camera faces one of them, the one
// nearest the centre first and then the same one as the camera turns, not
// the point between them.
func TestTwoBarsAreTwoMarks(t *testing.T) {
	s := testSpec()
	img := image.NewRGBA(image.Rect(0, 0, 400, 300))
	bar := func(x int) {
		for y := 100; y < 103; y++ {
			for xx := x - 10; xx < x+10; xx++ {
				img.SetRGBA(xx, y, color.RGBA{240, 64, 90, 255})
			}
		}
	}
	bar(150)
	bar(330)
	ft := s.Measure(img)
	if len(ft.Marks) != 2 || math.Abs(ft.MarkerX-150) > 1 {
		t.Fatalf("marks %+v, faced x %.1f", ft.Marks, ft.MarkerX)
	}
	f, _ := New(s, Params{YawPxPerDeg: 5})
	t0 := time.Unix(100, 0)
	f.OnFrame(ft, Checks{}, t0)
	if math.Abs(f.f.MarkerX-150) > 1 {
		t.Fatalf("first frame faces x %.1f", f.f.MarkerX)
	}
	// the camera turned 10° right: both bars moved left; the one at 330
	// is now nearer the centre, yet the fighter keeps the one it faced
	focal := 200 / math.Tan(75*math.Pi/360)
	f.cmds = append(f.cmds, command{at: t0.Add(50 * time.Millisecond), yaw: 10})
	shift := func(x float64) float64 {
		a := math.Atan((x-200)/focal)*180/math.Pi - 10
		return 200 + focal*math.Tan(a*math.Pi/180)
	}
	ft.Marks = []Mark{{X: shift(150), Y: 101, Pixels: 60}, {X: shift(330), Y: 101, Pixels: 60}}
	ft.MarkerX = ft.Marks[1].X // Measure's choice, the nearest the centre
	f.OnFrame(ft, Checks{}, t0.Add(100*time.Millisecond))
	if math.Abs(f.f.MarkerX-shift(150)) > 1 {
		t.Fatalf("faces x %.1f, the tracked bar is at %.1f", f.f.MarkerX, shift(150))
	}
}

// What a spec cannot mean is refused.
func TestSpecRefusesWhatCannotWork(t *testing.T) {
	for want, change := range map[string]func(*Spec){
		"above hi":         func(s *Spec) { s.NameColor = Color{Lo: [3]uint8{255, 230, 110}, Hi: [3]uint8{200, 150, 0}} },
		"marker_color":     func(s *Spec) { s.MarkerColor = Color{} },
		"hp_color":         func(s *Spec) { s.HPColor = Color{} },
		"danger zone ring": func(s *Spec) { s.Danger = []Zone{{Name: "ring", Box: Box{0, 0, 10, 10}, Min: 5}} },
		"after names":      func(s *Spec) { s.Skills[1].After, s.Skills[1].WithinMS = "strike", 500 },
		"nowhere":          func(s *Spec) { s.Skills[1].After, s.Skills[1].WithinMS = "nowhere", 500 },
		"round in a circle": func(s *Spec) {
			s.Skills[1].After, s.Skills[1].WithinMS, s.Skills[2].After, s.Skills[2].WithinMS = "basic", 500, "strike", 500
		},
	} {
		s := testSpec()
		change(&s)
		err := s.Validate()
		if want == "nowhere" {
			want = "after names"
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	s := testSpec()
	s.Skills[1].After, s.Skills[1].WithinMS = "basic", 500
	if err := s.Validate(); err != nil {
		t.Fatalf("a combo: %v", err)
	}
}

// failingWorld reports an error after a key went down.
type failingWorld struct {
	*liveWorld
	fail string
}

func (f *failingWorld) Key(ctx context.Context, key string, down bool) error {
	err := f.liveWorld.Key(ctx, key, down)
	if down && key == f.fail {
		return errors.New("the pipe broke after the key went down")
	}
	return err
}

// A press that reached the game and then failed is still released when
// the fight ends on that error.
func TestRunReleasesAPressThatFailed(t *testing.T) {
	lw := &liveWorld{w: &world{bearing: 0, selected: true, enemyHP: 100, hp: 1}, held: map[string]time.Time{}, holds: map[string][]time.Duration{}}
	f, err := New(testSpec(), Params{YawPxPerDeg: 5})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := Run(ctx, f, &failingWorld{lw, "LMB"}, RunOptions{}); err == nil {
		t.Fatal("the failed press did not end the fight")
	}
	if len(lw.held) != 0 {
		t.Fatalf("still down: %v", lw.held)
	}
}

// The exit nodes are read on every frame, so a fight ends on the first
// frame that shows the dialogue.
func TestRunReadsTheExitOnEveryFrame(t *testing.T) {
	lw := &liveWorld{w: &world{bearing: 0, selected: true, enemyHP: 100, hp: 1}, held: map[string]time.Time{}, holds: map[string][]time.Duration{}}
	f, _ := New(testSpec(), Params{YawPxPerDeg: 5})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	frames, checks := 0, 0
	res, err := Run(ctx, f, lw, RunOptions{
		Check: func(context.Context, image.Image) (Checks, error) { checks++; return Checks{}, nil },
		Exit: func(context.Context, image.Image) (bool, error) {
			frames++
			return frames >= 8, nil
		}})
	if err != nil || !res.Last.Done || frames != 8 || checks >= frames {
		t.Fatalf("%v %+v: exit read on %d frames, checks on %d", err, res, frames, checks)
	}
}

// A forbidden target (a trap, the quest object being searched) is never
// attacked, even while something else hits the character: the fighter
// looks for another target instead (rehearse-review.md §2.2).
func TestAForbiddenTargetIsNotFoughtEvenWhenHit(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2})
	n, fwd, last := feed(f, 5*time.Second, func(ms int) (Features, Checks) {
		ft := enemyAhead(46, 46, 46)
		ft.HP = 0.9 - float64(ms)/15000 // falling: something hits
		return ft, Checks{Forbidden: true}
	})
	for _, k := range []string{"E", "R", "T", "LMB", "RMB"} {
		if n[k] > 0 {
			t.Errorf("pressed %s %d times at a forbidden target", k, n[k])
		}
	}
	if fwd > 0 || n["TAB"] == 0 || !last.Status.Forbidden {
		t.Fatalf("forward %d ticks, presses %v, end %+v", fwd, n, last)
	}
}

// A defence entered on a hit the recipe's state saw answers at once,
// without waiting for another hit (rehearse-review.md §2.3).
func TestADefenceTakesTheRecipesHit(t *testing.T) {
	f, _ := New(slottedSpec(), Params{YawPxPerDeg: 7.2, WaitHitMS: 1500})
	n, _, last := feed(f, 2*time.Second, func(int) (Features, Checks) {
		// health steady (between an enemy's slow attacks), nothing selected
		return Features{HP: 0.7, Bright: make([]float64, 6), Width: 400, Height: 300}, Checks{Hit: true}
	})
	if n["TAB"] == 0 || last.Status.Waiting {
		t.Fatalf("the recipe's hit was not answered: presses %v, end %+v", n, last)
	}
}
