package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/portwatcher/aliceloop/pkg/follow"
	"github.com/portwatcher/aliceloop/pkg/map3d"
)

// Testing the follower without the game (docs/follow.md §7):
//
//	aliceloop follow MAP --replay RUN      a recorded run's fixes and input through the estimate,
//	                                       as recorded and with fixes thinned, withheld or wrong
//	aliceloop follow MAP --simulate ...    the leg walked in a simulated game on the map's route
//
// Neither starts the model service: a replay reads the fixes the run got,
// a simulation makes its own.

// followRunInfo is run.json of a follow run's directory: what the run was
// started with, so a replay needs no flags.
type followRunInfo struct {
	Map         string       `json:"map"`
	From        float64      `json:"from"`
	To          float64      `json:"to,omitempty"`
	Swim        [][2]float64 `json:"swim,omitempty"`
	Blind       [][2]float64 `json:"blind,omitempty"`
	YawPx       float64      `json:"yaw_px"`
	PitchPx     float64      `json:"pitch_px"`
	InvertPitch bool         `json:"invert_pitch,omitempty"`
	Lookahead   float64      `json:"lookahead,omitempty"`
	PitchOffset float64      `json:"pitch_offset,omitempty"`
	ArmRatio    float64      `json:"arm_ratio,omitempty"`
	ArmStart    float64      `json:"arm_start,omitempty"`
	Adapt       bool         `json:"adapt"`
	Sprint      string       `json:"sprint,omitempty"`
	SprintS     float64      `json:"sprint_s,omitempty"`
	SprintRestS float64      `json:"sprint_rest_s,omitempty"`
	HFOV        float64      `json:"hfov,omitempty"`
	FixMS       int          `json:"fix_ms,omitempty"`
	Live        string       `json:"live,omitempty"` // the map's live log this run wrote its fixes to
}

func (i followRunInfo) spans() []follow.Span {
	out := make([]follow.Span, 0, len(i.Swim))
	for _, s := range i.Swim {
		out = append(out, follow.Span{From: s[0], To: s[1], Mode: follow.Swim})
	}
	return out
}

func (i followRunInfo) params(hold bool) follow.Params {
	p := follow.Params{From: i.From, To: i.To, Lookahead: i.Lookahead, PitchOffsetDeg: i.PitchOffset, ArmRatio: i.ArmRatio, ArmStart: i.ArmStart, Hold: hold, AdaptGains: i.Adapt,
		SprintRestS: i.SprintRestS, Blind: i.Blind}
	if i.Sprint != "" {
		p.SprintS = i.SprintS
	}
	return p
}

func (i followRunInfo) gains() follow.Gains {
	return follow.Gains{YawPxPerDeg: i.YawPx, PitchPxPerDeg: i.PitchPx, InvertPitch: i.InvertPitch}
}

// mergeRunInfo is a recorded run's settings with the command line's in
// place of those it gives.
func mergeRunInfo(rec, cli followRunInfo, given map[string]bool) followRunInfo {
	out := rec
	set := map[string]func(){
		"from": func() { out.From = cli.From }, "to": func() { out.To = cli.To },
		"swim": func() { out.Swim = cli.Swim }, "blind": func() { out.Blind = cli.Blind },
		"yaw-px": func() { out.YawPx = cli.YawPx }, "pitch-px": func() { out.PitchPx = cli.PitchPx },
		"invert-pitch": func() { out.InvertPitch = cli.InvertPitch }, "lookahead": func() { out.Lookahead = cli.Lookahead },
		"pitch-offset": func() { out.PitchOffset = cli.PitchOffset }, "adapt": func() { out.Adapt = cli.Adapt },
		"arm-ratio": func() { out.ArmRatio = cli.ArmRatio },
		"sprint":    func() { out.Sprint = cli.Sprint }, "sprint-s": func() { out.SprintS = cli.SprintS },
		"sprint-rest-s": func() { out.SprintRestS = cli.SprintRestS },
	}
	for name, apply := range set {
		if given[name] {
			apply()
		}
	}
	return out
}

func writeRunInfo(dir string, i followRunInfo) error {
	raw, err := json.MarshalIndent(i, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "run.json"), raw, 0o644)
}

func readRunInfo(dir string) (followRunInfo, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if os.IsNotExist(err) {
		return followRunInfo{}, false, nil
	}
	if err != nil {
		return followRunInfo{}, false, err
	}
	var i followRunInfo
	if err := json.Unmarshal(raw, &i); err != nil {
		return followRunInfo{}, false, fmt.Errorf("%s/run.json: %w", dir, err)
	}
	return i, true, nil
}

// loadRecord reads a follow run's timeline.jsonl as a record to replay. A
// timeline written before fixes kept their pose takes the poses from the
// map's live log of the same run (live), matched by the frame's time.
func loadRecord(dir, live string) (follow.Record, error) {
	var rec follow.Record
	poses := map[int64]map3d.Fix{}
	if live != "" {
		if err := eachLine(live, func(line []byte) error {
			var r map3d.LiveRow
			if err := json.Unmarshal(line, &r); err != nil {
				return err
			}
			poses[r.At.UnixNano()] = r.Fix
			return nil
		}); err != nil {
			return rec, err
		}
	}
	missing := 0
	err := eachLine(filepath.Join(dir, "timeline.jsonl"), func(line []byte) error {
		var r followRow
		if err := json.Unmarshal(line, &r); err != nil {
			return err
		}
		switch r.Kind {
		case "tick":
			in := follow.RecordedInput{At: r.At, DX: r.DX, DY: r.DY, Forward: r.Forward}
			if r.Status != nil {
				in.Sprint = r.Status.Sprint
			}
			rec.Inputs = append(rec.Inputs, in)
		case "fix":
			fix := map3d.Fix{State: r.State, Inliers: r.Inliers, Position: r.Pos, Forward: r.View, RouteT: r.RouteT}
			if r.State == map3d.StateLocated && len(r.Pos) != 3 {
				full, ok := poses[r.At.UnixNano()]
				if !ok {
					missing++
					return nil
				}
				fix = full
			}
			wait := time.Duration(r.MS * float64(time.Millisecond))
			if wait <= 0 {
				wait = 150 * time.Millisecond
			}
			rec.Fixes = append(rec.Fixes, follow.RecordedFix{At: r.At, Arrived: r.At.Add(wait), Fix: fix})
		}
		return nil
	})
	if err != nil {
		return rec, err
	}
	if missing > 0 && len(rec.Fixes) == 0 {
		return rec, fmt.Errorf("%s/timeline.jsonl was written before fixes kept their pose: pass the map's live log of that run with --live "+
			"(~/.aliceloop/maps/MAP/live/locate-*.jsonl)", dir)
	}
	if len(rec.Inputs) == 0 || len(rec.Fixes) == 0 {
		return rec, fmt.Errorf("%s/timeline.jsonl has %d input rows and %d fixes: nothing to replay", dir, len(rec.Inputs), len(rec.Fixes))
	}
	return rec, nil
}

func eachLine(path string, fn func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
	for n := 1; sc.Scan(); n++ {
		if len(sc.Bytes()) == 0 {
			continue
		}
		if err := fn(sc.Bytes()); err != nil {
			return fmt.Errorf("%s line %d: %w", path, n, err)
		}
	}
	return sc.Err()
}

// followScore replays a recorded run through the follower's estimate: as
// recorded, with a fix only every half second and every second, with one
// fix in seven a wrong one, and with the fixes withheld for one, two and
// five seconds at every place of the run. It prints how far the believed
// progress and view were from each recorded fix.
func followScore(track *follow.Track, info followRunInfo, rec follow.Record, stdout io.Writer) error {
	mk := func() (*follow.Follower, error) { return follow.New(track, info.gains(), info.params(false)) }
	located := 0
	for _, f := range rec.Fixes {
		if f.Fix.Located() {
			located++
		}
	}
	span := rec.Inputs[len(rec.Inputs)-1].At.Sub(rec.Inputs[0].At).Seconds()
	fmt.Fprintf(stdout, "%d fixes (%d located) and %d input rows over %.1f s; gains %.1f and %.1f px a degree; blind stretches %v\n\n",
		len(rec.Fixes), located, len(rec.Inputs), span, info.YawPx, info.PitchPx, info.Blind)
	fmt.Fprintln(stdout, armLine(track, info, rec))
	fmt.Fprintln(stdout, "The believed progress and view against each recorded fix (the fix is the truth, to its own noise),")
	fmt.Fprintln(stdout, "outside the stretches declared blind.")
	fmt.Fprintf(stdout, "%-26s %6s %6s   %-33s %-16s %s\n", "fixes given", "fed", "aside", "progress error, map units", "view error, deg", "")
	fmt.Fprintf(stdout, "%-26s %6s %6s   %7s %7s %7s %9s  %7s %7s\n", "", "", "", "p50", "p90", "max", "at route", "p50", "p90")
	open := func(s follow.Sample) bool { return !s.Blind }
	rows := []struct {
		name   string
		change follow.Change
	}{
		{"as recorded", nil},
		{"one every 0.5 s", follow.Thin(500 * time.Millisecond)},
		{"one every 1 s", follow.Thin(time.Second)},
		{"one in 7 wrong", follow.WrongFixes(track, 7, 1)},
	}
	for _, r := range rows {
		tr, err := rec.Replay(mk, r.change)
		if err != nil {
			return fmt.Errorf("%s: %w", r.name, err)
		}
		s := tr.Summarize(open)
		note := ""
		if s.Wrong > 0 {
			note = fmt.Sprintf("%d wrong, %d believed", s.Wrong, s.Fooled)
		}
		if s.Err != "" {
			note += " stopped: " + s.Err
		}
		fmt.Fprintf(stdout, "%-26s %6d %6d   %7.2f %7.2f %7.2f %9s  %7.1f %7.1f  %s\n", r.name, s.Fed, s.Gated, s.ProgressP50, s.ProgressP90,
			s.ProgressMax, clock(s.WorstS), s.ViewP50, s.ViewP90, note)
		if b := tr.Summarize(func(s follow.Sample) bool { return s.Blind }); r.change == nil && b.N > 0 {
			defer fmt.Fprintf(stdout, "\nOn the stretches declared blind the fixes are not used; against the %d the run still got there the progress was off by "+
				"%.2f at the median and %.2f at most (at route %s).\n", b.N, b.ProgressP50, b.ProgressMax, clock(b.WorstS))
		}
	}
	fmt.Fprintln(stdout, "\nNo fixes for a while, tried at every place of the run: the progress error when the fixes come back.")
	fmt.Fprintf(stdout, "%-26s %6s   %7s %7s %7s %9s  %s\n", "without fixes for", "places", "p50", "p90", "worst", "at route", "")
	for _, length := range []time.Duration{time.Second, 2 * time.Second, 5 * time.Second} {
		b, err := rec.Blind(mk, length, length/2)
		if err != nil {
			fmt.Fprintf(stdout, "%-26s %s\n", length, err)
			continue
		}
		note := ""
		if b.Declared > 0 {
			note = fmt.Sprintf("%d places on a stretch declared blind left out", b.Declared)
		}
		fmt.Fprintf(stdout, "%-26s %6d   %7.2f %7.2f %7.2f %9s  %s\n", length, b.Places, b.P50, b.P90, b.Worst, clock(b.WorstS), note)
	}
	fmt.Fprintln(stdout, "\nOutside a stretch declared blind the follower stops moving after the coast time (2.5 s); the 5 s row is how far")
	fmt.Fprintln(stdout, "off the progress would be if it kept going, as it does on a blind stretch.")
	return nil
}

// armLine says how far behind the actor the run's camera hung, measured
// from its own fixes, against the author's on the leg: the follower takes
// the player's arm for the author's times --arm-ratio (pkg/follow/arm.go).
func armLine(track *follow.Track, info followRunInfo, rec follow.Record) string {
	author := track.Arm(info.From, info.To)
	scored := "the replay measures the ratio as it goes, as a run does"
	if info.ArmRatio > 0 {
		scored = fmt.Sprintf("the replay goes by --arm-ratio %.2f", info.ArmRatio)
	}
	live, turns := rec.Arm()
	switch {
	case live == 0:
		return fmt.Sprintf("camera arm: the author's %.1f map units on this leg; the run turned too little to measure the player's (%s)\n", author, scored)
	case author == 0:
		return fmt.Sprintf("camera arm: the player's %.1f map units (turns %.2f); the route turns too little to measure the author's\n", live, turns)
	}
	return fmt.Sprintf("camera arm: the player's %.1f map units, measured from this run's fixes (turns %.2f); the author's %.1f on this leg, a ratio of %.2f; %s\n",
		live, turns, author, live/author, scored)
}

// writeRecord writes a record as a follow run's directory: run.json and a
// timeline with the fixes and a row of input every 50 ms, the mouse summed,
// as a live run writes them.
func writeRecord(dir string, info followRunInfo, rec follow.Record) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tl, err := newTimeline(dir)
	if err != nil {
		return err
	}
	defer tl.close()
	start := time.Time{}
	if len(rec.Inputs) > 0 {
		start = rec.Inputs[0].At
	}
	next, dx, dy := 0, 0, 0
	var lastRow time.Time
	for _, in := range rec.Inputs {
		for ; next < len(rec.Fixes) && !rec.Fixes[next].At.After(in.At); next++ {
			x := rec.Fixes[next]
			tl.write(followRow{Kind: "fix", At: x.At, T: x.At.Sub(start).Seconds(), State: x.Fix.State, Inliers: x.Fix.Inliers,
				MS: float64(x.Arrived.Sub(x.At).Milliseconds()), Pos: x.Fix.Position, View: x.Fix.Forward})
		}
		dx, dy = dx+in.DX, dy+in.DY
		if in.At.Sub(lastRow) >= 50*time.Millisecond {
			st := follow.Status{Sprint: in.Sprint}
			tl.write(followRow{Kind: "tick", At: in.At, T: in.At.Sub(start).Seconds(), Status: &st, DX: dx, DY: dy, Forward: in.Forward})
			lastRow, dx, dy = in.At, 0, 0
		}
	}
	return writeRunInfo(dir, info)
}

// simFlags are the simulated game's options of aliceloop follow --simulate.
type simFlags struct {
	pace, gainError, arm, offset, yaw *float64
	fixMS, wrong                      *int
	seed                              *int64
	blind                             spans
	record                            *string
}

func (s *simFlags) options() follow.SimOptions {
	o := follow.SimOptions{PaceRatio: *s.pace, GainError: *s.gainError, Arm: *s.arm, WrongEvery: *s.wrong, Seed: *s.seed,
		StartOffset: *s.offset, StartYaw: *s.yaw, FixEvery: time.Duration(*s.fixMS) * time.Millisecond}
	for _, b := range s.blind {
		o.Blind = append(o.Blind, [2]float64{b.From, b.To})
	}
	return o
}

// followSimulate walks the leg in the simulated game and prints how it
// went; with record it also writes the run as a follow run's directory, to
// replay.
func followSimulate(track *follow.Track, info followRunInfo, o follow.SimOptions, record string, stdout io.Writer) error {
	f, err := follow.New(track, info.gains(), info.params(false))
	if err != nil {
		return err
	}
	var rec follow.Record
	if record != "" {
		o.Record = &rec
	}
	res, err := follow.Simulate(track, f, info.gains(), o)
	if err != nil {
		return err
	}
	if record != "" {
		if err := writeRecord(record, info, rec); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "recorded to %s (aliceloop follow MAP --replay %s)\n", record, record)
	}
	arm := fmt.Sprintf("the author's own arm behind (%.1f map units at the median)", track.Arm(info.From, info.To))
	if o.Arm > 0 {
		arm = fmt.Sprintf("%.1f map units behind (the author's %.1f at the median)", o.Arm, track.Arm(info.From, info.To))
	}
	fmt.Fprintf(stdout, "simulated game: pace x%.2f, gains off by %+.0f%%, camera %s, a fix every %d ms, blind %v, one fix in %d wrong\n",
		orDefault(o.PaceRatio, 1), 100*o.GainError, arm,
		orDuration(o.FixEvery, follow.SimDefaults.FixEvery).Milliseconds(), o.Blind, o.WrongEvery)
	fmt.Fprintf(stdout, "arrived %v in %.1f s of game time; the actor off the route %.1f map units at the median, %.1f at most; ended %.1f short of the leg's end\n",
		res.Arrived, res.Seconds, res.OffsetP50, res.OffsetMax, res.EndGap)
	fmt.Fprintf(stdout, "%d fixes, %d of them wrong, %d set aside; pace learned x%.2f; camera arm x%.2f the author's at the end\n",
		res.Fixes, res.Wrong, res.Gated, res.Pace, res.ArmRatio)
	if !res.Arrived {
		return errors.New("the simulated run did not arrive: " + res.Err)
	}
	return nil
}

func orDefault(v, d float64) float64 {
	if v == 0 {
		return d
	}
	return v
}

func orDuration(v, d time.Duration) time.Duration {
	if v == 0 {
		return d
	}
	return v
}
