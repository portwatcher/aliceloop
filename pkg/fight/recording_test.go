package fight

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/state"
)

// aion2 is the Aion 2 main quest's profile since the owner's settings of
// 2026-11-17: an attack selects an enemy nearby and the game walks the
// character to it and turns it; the macro on F10 runs every attack. The
// recipe's combat block (examples/aion2_main_quest/gen/generate.py) as the
// owner played the recording, selecting by attacking; the recipe since
// selects with Tab, the attack's selection reaching too short.
func aion2() Profile {
	return Profile{
		Roles: []string{RoleTarget, RoleWanted, RoleForbidden, RoleTargetHP, RoleDistance, RoleSelfHP, RoleHit,
			RoleExit, RoleFrozen, RoleBearing, WhenRole("potion")},
		Acquire:   Acquire{Kind: AcquireOnAttack},
		Face:      Auto,
		Approach:  Approach{Kind: Auto},
		Rotation:  Rotation{Kind: RotationHold, Key: "F10"},
		Evade:     &Evade{Key: "SHIFT", Release: true, MinIntervalMS: 3000},
		Deselect:  "ESC",
		Reach:     5,
		Keys:      []KeySpec{{Name: "potion", Key: "X", Phase: KeyAny, When: true, MinIntervalMS: 3000}},
		Move:      Move{Forward: "W", Back: "S", Left: "A", Right: "D", Jump: "SPACE"},
		Camera:    Camera{YawPxPerDeg: 7.2, PitchPxPerDeg: 13.6, Follow: true},
		Timing:    Timing{KillHP: 0.95},
		TimeoutMS: 180000,
	}
}

// recording17 is what the recipe's state read on the owner's recording of
// 2026-11-17 (32 s, a level 6 character on level 4 Forest Dratona), every
// quarter second from 5 s: the time, the target's health in percent (- no
// target), its distance, and whether it attacked the character (the target
// of the target). From aliceloop rehearse on the recording's frames.
const recording17 = `
5.00 99.5 11 0|5.25 100 11 0|5.50 51.5 11 1|5.75 50.6 1 1|6.00 99.0 1 0|6.25 98.9 1 0|6.50 13.4 12 0|6.75 13.3 11 1
7.00 13.3 8 1|7.25 13.3 5 1|7.50 13.3 3 1|7.75 - - 0|8.00 - - 0|8.25 - - 0|8.50 - - 0|8.75 - - 0|9.00 - - 0|9.25 - - 0
9.50 - - 0|9.75 - - 0|10.00 - - 0|10.25 98.5 18 0|10.50 99.5 18 0|10.75 99.7 18 0|11.00 99.7 16 0|11.25 99.5 15 0
11.50 100 14 0|11.75 100 13 0|12.00 100 11 0|12.25 100 10 0|12.50 100 10 0|12.75 100 8 0|13.00 100 6 0|13.25 99.8 4 0
13.50 99.5 4 0|13.75 - - 0|14.00 - - 0|14.25 - - 0|14.50 - - 0|14.75 - - 0|15.00 98.0 9 0|15.25 97.7 9 0|15.50 97.6 9 0
15.75 97.5 3 0|16.00 97.6 3 0|16.25 97.6 3 0|16.50 97.8 3 0|16.75 98.1 14 0|17.00 97.6 13 0|17.25 97.8 12 0|17.50 97.0 11 0
17.75 97.3 9 0|18.00 97.5 8 0|18.25 97.6 7 0|18.50 97.6 6 0|18.75 97.8 4 0|19.00 48.1 4 0|19.25 - - 0|19.50 - - 0
19.75 - - 0|20.00 - - 0|20.25 99.3 5 0|20.50 100 4 0|20.75 53.0 4 1|21.00 53.0 0 1|21.25 - - 0|21.50 - - 0
21.75 100 15 0|22.00 100 15 0|22.25 - - 0|22.50 - - 0|22.75 - - 0|23.00 - - 0|23.25 - - 0|23.50 - - 0`

type sampleFacts struct {
	at       time.Duration
	present  bool
	hp, dist float64
	aggro    bool
}

func parseRecording(t *testing.T) []sampleFacts {
	t.Helper()
	var out []sampleFacts
	for _, rec := range strings.FieldsFunc(recording17, func(r rune) bool { return r == '|' || r == '\n' }) {
		f := strings.Fields(rec)
		if len(f) != 4 {
			t.Fatalf("bad sample %q", rec)
		}
		sec, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			t.Fatal(err)
		}
		s := sampleFacts{at: time.Duration(sec * float64(time.Second)), aggro: f[3] == "1", present: f[1] != "-"}
		if s.present {
			s.hp, _ = strconv.ParseFloat(f[1], 64)
			s.dist, _ = strconv.ParseFloat(f[2], 64)
			s.hp /= 100
		}
		out = append(out, s)
	}
	return out
}

// replay gives the engine, at each moment, the last sample whose frame had
// reached it (a frame shows 100 ms after its capture).
type replay struct {
	samples []sampleFacts
	base    time.Time
	now     time.Time
}

const replayLag = 100 * time.Millisecond

func (r *replay) cur() (sampleFacts, time.Time, bool) {
	var got sampleFacts
	ok := false
	for _, s := range r.samples {
		if r.base.Add(s.at + replayLag).After(r.now) {
			break
		}
		got, ok = s, true
	}
	return got, r.base.Add(got.at), ok
}

func (r *replay) Holds(role string) state.Tri {
	s, _, ok := r.cur()
	if !ok {
		return state.Unknown
	}
	switch role {
	case RoleTarget:
		return tri(s.present)
	case RoleWanted:
		return tri(s.present && s.dist <= 25)
	case RoleHit:
		return tri(s.aggro)
	case RoleForbidden, RoleExit, RoleFrozen, WhenRole("potion"):
		return state.False
	}
	return state.Unknown
}

func (r *replay) Number(role string) (float64, time.Time, bool) {
	s, at, ok := r.cur()
	switch {
	case !ok:
		return 0, time.Time{}, false
	case role == RoleSelfHP:
		return 0.99, at, true
	case !s.present:
		return 0, time.Time{}, false
	case role == RoleTargetHP:
		return s.hp, at, true
	case role == RoleDistance:
		return s.dist, at, true
	}
	return 0, time.Time{}, false
}

func (r *replay) Bearing() (float64, float64, time.Time, bool) { return 0, 0, time.Time{}, false }

// fightFrom runs one fight from the moment the recipe would start it until
// the engine ends it or the recording does; it gives the result and the
// ticks' outputs with their moments.
func fightFrom(t *testing.T, from time.Duration) (Result, []time.Duration, []Output) {
	t.Helper()
	r := &replay{samples: parseRecording(t), base: time.Unix(1000, 0)}
	e := engine(t, aion2())
	var ats []time.Duration
	var outs []Output
	// past the recording no target shows: the fight's grace runs out
	end := r.samples[len(r.samples)-1].at + 30*time.Second
	for at := from; at <= end; at += 10 * time.Millisecond {
		r.now = r.base.Add(at)
		out := e.Tick(r.now, r)
		ats, outs = append(ats, at), append(outs, out)
		if out.Done {
			return out.Result, ats, outs
		}
	}
	t.Fatalf("the fight from %v did not end by the recording's end", from)
	return Result{}, nil, nil
}

// The recording as one fight from the first target on (5 s), the way the
// recipe starts it. The targets: a Dratona struck to half, the game
// selecting the next at once (its bar back to full), that one struck to an
// eighth and gone; one walked in on from 18 m and taken whole by a
// critical blow between two frames (13.75 s); two more struck to half and
// gone (19.25 s, 21.25 s); one at 15 m the owner let go (22.25 s). A
// target gone after its health fell is a kill (kill_hp 0.95: the chat
// names no kill); the critical blow's target never read below 99.5% and
// the one let go was not hurt, so both are unverified. While the
// character is hit (the target of the target) the fight stays open and
// keeps the macro held, which takes the next target.
//
// The game selects, walks and turns: the macro is held while a target is
// selected and nothing else is pressed. The replay gives no bearing (a
// recording cannot answer the camera's turns): the camera looks round for
// each target once at most and never pitches; its following is
// follow_test.go's, in the closed loop.
func TestRecordingKillsTheTargetsTheGameSelects(t *testing.T) {
	samples := parseRecording(t)
	res, ats, outs := fightFrom(t, 5*time.Second)
	want(t, res, OutcomeKilled, "")
	if res.Kills != 4 || res.Unverified != 2 {
		t.Fatalf("kills %d, unverified %d; want 4 and 2 (%+v)", res.Kills, res.Unverified, res)
	}
	shown := func(at time.Duration) bool {
		// a target selected, wanted, on frames that had reached the engine
		// for a while (a phase's own short stay aside)
		ok := false
		for _, s := range samples {
			if s.at+replayLag > at-400*time.Millisecond {
				break
			}
			ok = s.present && s.dist <= 25
		}
		return ok
	}
	turned := 0
	for i, out := range outs {
		for _, tap := range out.Taps {
			t.Errorf("tapped %s at %v: the game selects, walks and turns", tap.Key, ats[i])
		}
		if out.DY != 0 {
			t.Fatalf("pitched the camera at %v with no bearing shown", ats[i])
		}
		turned += abs(out.DX)
		for _, k := range out.Hold {
			if k != "F10" {
				t.Fatalf("held %s at %v", k, ats[i])
			}
		}
		if shown(ats[i]) && shown(ats[i]-300*time.Millisecond) && !slices.Contains(out.Hold, "F10") {
			t.Fatalf("the macro was let go at %v with a target selected", ats[i])
		}
	}
	if targets := res.Kills + res.Unverified; float64(turned) > float64(targets)*(360*7.2+8) {
		t.Fatalf("the camera turned %d px for %d targets, more than a look round each", turned, targets)
	}
}
