package combat

import (
	"testing"
	"time"
)

// stepper feeds a fighter hand-made frames in simulated time.
type stepper struct {
	f   *Fighter
	now time.Time
	ft  Features
	c   Checks
}

func newStepper(t *testing.T, s Spec, p Params) *stepper {
	t.Helper()
	p.YawPxPerDeg = 5
	f, err := New(s, p)
	if err != nil {
		t.Fatal(err)
	}
	// a selected enemy straight ahead, in reach, full health
	ft := Features{Target: true, Marker: true, MarkerX: 200, MarkerY: 100, HP: 1, Width: 400, Height: 300,
		Bright: make([]float64, len(s.Skills)), Ready: make([]bool, len(s.Skills))}
	for i := range ft.Ready {
		ft.Ready[i] = true
	}
	return &stepper{f: f, now: time.Unix(1000, 0), ft: ft}
}

// at advances to ms milliseconds and ticks, a frame every 100 ms.
func (s *stepper) at(ms int) Decision {
	var d Decision
	for t := s.now; !t.After(time.Unix(1000, 0).Add(time.Duration(ms) * time.Millisecond)); t = t.Add(10 * time.Millisecond) {
		if t.Sub(time.Unix(1000, 0))%(100*time.Millisecond) == 0 {
			s.f.OnFrame(s.ft, s.c, t)
		}
		d = s.f.Tick(t)
		s.now = t.Add(10 * time.Millisecond)
		if d.Press != "" || d.Done {
			return d
		}
	}
	return d
}

func learnSpec() Spec {
	s := testSpec()
	s.Skills = []Skill{{Name: "strike", Key: "E", Slot: &Box{300, 270, 20, 20}, IntervalMS: 300}, {Name: "basic", Key: "LMB", IntervalMS: 300}}
	return s
}

// Without ready_min the fighter learns the icon's ready level from its own
// presses: dark after a press means cooling down, bright again ready.
func TestFighterLearnsWhenASkillCoolsDown(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{})
	st.ft.Bright[0] = 180
	if d := st.at(0); d.Press != "E" {
		t.Fatalf("first: %+v", d)
	}
	st.ft.Bright[0] = 60 // the cooldown's shade
	if d := st.at(400); d.Press != "LMB" {
		t.Fatalf("cooling: %+v", d)
	}
	if d := st.at(1200); d.Press == "E" {
		t.Fatalf("pressed while dark: %+v", d)
	}
	st.ft.Bright[0] = 170 // bright again
	for i := 0; i < 5; i++ {
		if d := st.at(1300 + 300*i); d.Press == "E" {
			return
		}
	}
	t.Fatal("never pressed again once ready")
}

// A heavy hit, a danger node or a danger zone rolls aside: the evade key
// with a side key held, at most once every evade_every_ms.
func TestFighterRollsAsideFromDanger(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{Evade: "SHIFT", StrafeLeft: "A", StrafeRight: "D", StrafeMS: 2000})
	st.at(500)
	st.ft.HP = 0.7 // a heavy hit
	d := st.at(700)
	for d.Press != "SHIFT" && st.now.Before(time.Unix(1000, 0).Add(900*time.Millisecond)) {
		d = st.at(int(st.now.Sub(time.Unix(1000, 0)).Milliseconds()))
	}
	if d.Press != "SHIFT" || d.Strafe == "" || d.Forward || d.Status.Evading != "heavy hit" {
		t.Fatalf("after a heavy hit: %+v", d)
	}
	st.c.Danger = true
	if d := st.at(1500); d.Press == "SHIFT" {
		t.Fatalf("rolled again within evade_every_ms: %+v", d)
	}
	for ms := 3800; ms < 4500; ms += 50 {
		if d := st.at(ms); d.Press == "SHIFT" {
			if d.Status.Evading != "danger" {
				t.Fatalf("%+v", d.Status)
			}
			return
		}
	}
	t.Fatal("did not roll from the danger node")
}

func TestFighterStepsBackFromATargetTooClose(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{})
	st.c.Close = true
	if d := st.at(100); !d.Back || d.Forward {
		t.Fatalf("%+v", d)
	}
}

// A walk in that does not arrive jumps, then gives the target up.
func TestFighterJumpsThenGivesUpAWalkThatDoesNotArrive(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{ApproachMS: 1000})
	st.c.Far = true
	var keys []string
	for ms := 0; ms < 2600; ms += 20 {
		if d := st.at(ms); d.Press != "" {
			keys = append(keys, d.Press)
		}
	}
	jumped, selected := false, false
	for _, k := range keys {
		jumped = jumped || k == "SPACE"
		selected = selected || jumped && k == "TAB"
	}
	if !jumped || !selected {
		t.Fatalf("keys %v", keys)
	}
}

// Hit while the target is far: the nearest enemy is the one hitting.
func TestFighterTurnsOnWhatHitsIt(t *testing.T) {
	st := newStepper(t, learnSpec(), Params{ApproachMS: 60000})
	st.c.Far = true
	st.at(2500)
	st.ft.HP = 0.95
	for ms := 2600; ms < 3500; ms += 20 {
		if d := st.at(ms); d.Press == "TAB" {
			return
		}
	}
	t.Fatal("kept walking at the far target while something hit")
}
