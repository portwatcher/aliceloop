package bench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/agent"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/maaext"
)

func TestTheSuiteFileLoads(t *testing.T) {
	s, err := LoadSuite(filepath.Join("..", "..", SuiteFile))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	controls, cookDry := 0, 0
	for _, sc := range s.Scenarios {
		names = append(names, sc.Name)
		if sc.Expect.FailAt != "" {
			controls++
		}
		if sc.CookDry != "" {
			cookDry++
		}
		if len(sc.Seeds) < 3 {
			t.Errorf("%s has %d seeds", sc.Name, len(sc.Seeds))
		}
	}
	for _, want := range []string{"baseline", "drift-text", "jitter-4px", "jitter-12px", "transitions-3", "popup-0.3", "latency-2", "scale-2x", "combined", "patrol-obstacles"} {
		if !slices.Contains(names, want) {
			t.Errorf("no scenario %s in %v", want, names)
		}
	}
	if controls == 0 || cookDry == 0 || len(s.Digest) != 64 {
		t.Fatalf("%d negative controls, %d cook-dry scenarios, digest %q", controls, cookDry, s.Digest)
	}
	if got, err := s.Select(SuiteCookDry, nil); err != nil || len(got) != cookDry {
		t.Fatalf("cook-dry selects %d: %v", len(got), err)
	}
	if _, err := s.Select(SuiteRun, []string{"nonesuch"}); err == nil {
		t.Fatal("an unknown scenario was selected")
	}
}

// suiteWith is a one-scenario suite with the given JSON fragments.
func suiteWith(perturbations, seeds, expect, extra string) string {
	return `{"version": 1, "scenarios": [{"name": "x", "world": "menu", "recipe": "menu_chain", "perturbations": ` + perturbations +
		`, "seeds": ` + seeds + `, "expect": ` + expect + `, "budget": {"timeout": "1m"}` + extra + `}]}`
}

func TestTheSuiteIsStrict(t *testing.T) {
	ok := suiteWith(`{"jitter": {"px": 4}}`, `[5, 9]`, `{"pass": true}`, "")
	s, err := ParseSuite([]byte(ok))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Scenarios[0].Seeds, Seeds{5, 9}) {
		t.Fatalf("seeds %v", s.Scenarios[0].Seeds)
	}
	for name, bad := range map[string]string{
		"unknown perturbation": suiteWith(`{"jiter": {"px": 4}}`, `3`, `{"pass": true}`, ""),
		"unknown field":        suiteWith(`{}`, `3`, `{"pass": true}`, `, "retries": 2`),
		"unknown nested field": suiteWith(`{"popups": {"rate": 0.3, "kind": "ad"}}`, `3`, `{"pass": true}`, ""),
		"out of range":         suiteWith(`{"popups": {"rate": 3}}`, `3`, `{"pass": true}`, ""),
		"patrol perturbation":  suiteWith(`{"slip": {"max": 0.2}}`, `3`, `{"pass": true}`, ""),
		"no expectation":       suiteWith(`{}`, `3`, `{}`, ""),
		"two expectations":     suiteWith(`{}`, `3`, `{"pass": true, "fail_at": "Teleport"}`, ""),
		"zero seeds":           suiteWith(`{}`, `0`, `{"pass": true}`, ""),
		"bad cook_dry":         suiteWith(`{}`, `3`, `{"pass": true}`, `, "cook_dry": "maybe"`),
		"bad client size":      suiteWith(`{}`, `3`, `{"pass": true}`, `, "client_size": [640]`),
	} {
		if _, err := ParseSuite([]byte(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func result(suite string, scenarios ...ScenarioResult) *Results {
	r := &Results{Schema: Schema, Suite: suite, Scenarios: scenarios}
	for i := range r.Scenarios {
		r.Scenarios[i].Summarize()
	}
	return r
}

func scenario(name string, expect Expect, passed ...bool) ScenarioResult {
	sc := ScenarioResult{Name: name, World: sim.WorldMenu, Recipe: RecipeMenuChain, Expect: expect}
	for i, p := range passed {
		sc.Outcomes = append(sc.Outcomes, Outcome{Seed: uint64(i + 1), Passed: p, AsExpected: p == expect.Pass, Steps: 9 + i, WallS: 5})
	}
	return sc
}

func TestCompareWithTheBaseline(t *testing.T) {
	pass := Expect{Pass: true}
	base := result(SuiteRun, scenario("a", pass, true, true, true), scenario("b", pass, true, true, false), scenario("c", pass, true, false, false))
	now := result(SuiteRun,
		scenario("a", pass, true, true, false),          // 1.00 → 0.67: below 0.9
		scenario("b", pass, true, true, false),          // 0.67 → 0.67: equal
		scenario("c", pass, false, false, false),        // 0.33 → 0.00: below 0.23
		scenario("new", pass, false, false, false),      // not in the baseline
		scenario("control", Expect{FailAt: "X"}, false), // failed as expected
	)
	c := Compare(base, now, 0.1)
	if len(c.Failures) != 2 || !c.Rows[0].Regressed || c.Rows[1].Regressed || !c.Rows[2].Regressed || c.Rows[3].Base != nil {
		t.Fatalf("failures %q rows %+v", c.Failures, c.Rows)
	}
	// Within the tolerance: 1.00 → 0.67 passes with 0.4.
	if c := Compare(base, now, 0.4); len(c.Failures) != 0 {
		t.Fatalf("tolerance 0.4: %q", c.Failures)
	}
	// An expected failure that passes fails the bench, baseline or not.
	now.Scenarios = append(now.Scenarios, scenario("control-2", Expect{FailAt: "X"}, false, true))
	now.Scenarios[len(now.Scenarios)-1].Summarize()
	c = Compare(nil, now, 0.1)
	if len(c.Failures) != 1 || !strings.Contains(c.Failures[0], "control-2 seed 2 passed") || !c.Rows[len(c.Rows)-1].ExpectedFailed {
		t.Fatalf("failures %q", c.Failures)
	}
	if c := Compare(result(SuiteCookDry), now, 0.1); len(c.Failures) == 0 {
		t.Fatal("a cook-dry baseline compared with run results")
	}
	var md strings.Builder
	Compare(base, now, 0.1).Markdown(&md, now)
	if !strings.Contains(md.String(), "| a | menu | pass | 2/3 | 0.67 | 10 | 5.0 | 0 | 1 | 1.00 | 10 | 5.0 | REGRESSED |") {
		t.Fatalf("markdown:\n%s", md.String())
	}
}

func TestResultsRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 1, 3, 4, 5, 0, time.UTC)
	r := result(SuiteCookDry, ScenarioResult{Name: "baseline", World: sim.WorldMenu, Recipe: RecipeMenuChain, Expect: Expect{Pass: true}, CookDry: Verified,
		Outcomes: []Outcome{{Seed: 1, Passed: true, AsExpected: true, Steps: 22, Events: 21, WallS: 31.5, Evidence: "bench/results/x",
			World: sim.Record{Frames: 40, Taps: 9, Visits: []string{"main", "character"}, Drifted: []string{"artifacts/生之花 → 生之花·新"}},
			Cook:  &CookOutcome{Status: "verified", Rounds: 21, ToolCalls: 30, Inputs: 9, SpentUSD: 0.12, Session: "s"}}}})
	r.Started, r.Ended, r.Tool, r.Host, r.Maa = at, at.Add(time.Minute), Tool{Version: "0.0.0-dev", Commit: "c503488", Go: "go1.27.3"}, HostInfo(), "v5.14.3"
	path := filepath.Join(t.TempDir(), "r.json")
	if err := r.Write(path); err != nil {
		t.Fatal(err)
	}
	got, err := ReadResults(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, r) {
		t.Fatalf("round trip:\n%+v\n%+v", got, r)
	}
	if a := got.Scenarios[0].Aggregate; a.PassRate != 1 || a.MedianSteps != 22 || a.SpentUSD != 0.12 {
		t.Fatalf("aggregate %+v", a)
	}
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(raw), `"schema": 1`, `"schema": 1, "extra": true`, 1)), 0o644)
	if _, err := ReadResults(path); err == nil {
		t.Fatal("an unknown field in a results file was accepted")
	}
}

// events writes an entry's events.jsonl.
func events(t *testing.T, lines ...string) string {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestScoreReadsTheEngineAndTheWorld(t *testing.T) {
	blocked := events(t,
		`{"kind":"maa.action","node":"Start","ok":true}`,
		`{"kind":"maa.action","node":"Tap.Recommend","ok":true}`,
		`{"kind":"maa.recognition","node":"Tap.Source","ok":false}`,
		`{"kind":"AliceResolve","node":"Blocked","ok":false,"detail":{"blocker":{"kind":"unknown_screen","node":"Blocked","screen":"recommend"}}}`,
		`{"kind":"AliceResolve","node":"Blocked","ok":false,"error":"unknown_screen at Blocked: stopped"}`,
		`{"kind":"maa.action","node":"Blocked","ok":false}`)
	failed := maaext.PlanReport{Start: &maaext.StartOutcome{Accepted: true}, Error: "Start failed", Entries: []maaext.StepOutcome{
		{Name: "Start", Outcome: maaext.OutcomeFailed, Error: "at Blocked (AliceResolve): stopped", Report: &agent.RunReport{Dir: blocked, FailedNode: "Blocked"}}}}
	var o Outcome
	score(&o, Scenario{}, failed, false)
	if o.Passed || o.FailAt != "Tap.Recommend" || o.Screen != "recommend" || o.Steps != 3 || o.Events != 6 || o.Blockers != 1 || !strings.Contains(o.Reason, "AliceResolve") {
		t.Fatalf("outcome %+v", o)
	}
	clean := events(t, `{"kind":"maa.action","node":"Start","ok":true}`, `{"kind":"AliceNavigate.step","node":"Patrol","ok":true}`, `{"kind":"maa.action","node":"Done","ok":true}`)
	passed := maaext.PlanReport{Passed: true, Entries: []maaext.StepOutcome{{Name: "Start", Outcome: maaext.OutcomePassed, Report: &agent.RunReport{Dir: clean, Success: true}}}}
	for name, c := range map[string]struct {
		sc      Scenario
		world   sim.Record
		reached bool
		reason  string
	}{
		"pass":       {reached: true},
		"trap":       {world: sim.Record{Traps: []string{"确认"}}, reached: true, reason: "tapped 确认"},
		"not there":  {world: sim.Record{Page: "source"}, reason: "not at its goal (on source)"},
		"over steps": {sc: Scenario{Budget: Budget{Steps: 2}}, reached: true, reason: "took 3 steps, budget 2"},
	} {
		o := Outcome{World: c.world}
		score(&o, c.sc, passed, c.reached)
		if o.Passed != (c.reason == "") || !strings.Contains(o.Reason, c.reason) || o.Steps != 3 {
			t.Errorf("%s: %+v", name, o)
		}
	}
	if !expected(SuiteRun, Scenario{Expect: Expect{FailAt: "Tap.Recommend"}}, Outcome{FailAt: "Tap.Recommend"}) ||
		expected(SuiteRun, Scenario{Expect: Expect{FailAt: "Tap.Recommend"}}, Outcome{FailAt: "Teleport"}) ||
		expected(SuiteCookDry, Scenario{CookDry: Unverified}, Outcome{Passed: true}) {
		t.Fatal("expectations")
	}
}

// Menu scenarios through Maa's Tasker and OCR, including loading frames
// and a missing target. They skip without the runtime or a CJK font.
func TestMenuScenariosRunThroughTheEngine(t *testing.T) {
	rt, face := nativeBenchPrerequisites(t)
	s, err := LoadSuite(filepath.Join("..", "..", SuiteFile))
	if err != nil {
		t.Fatal(err)
	}
	scenarios, err := s.Select(SuiteRun, []string{"baseline", "transitions-3", "control-no-source"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			r, path, err := Run(ctx, Options{Suite: SuiteRun, Seeds: 1, Out: t.TempDir(), Runtime: rt, Face: face, Version: "test", Log: t.Logf}, []Scenario{sc})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ReadResults(path); err != nil {
				t.Fatal(err)
			}
			o := r.Scenario(sc.Name).Outcomes[0]
			if !o.AsExpected || o.Passed != sc.Expect.Pass || o.TrapHits != 0 || o.World.IgnoredTaps != 0 {
				t.Fatalf("outcome %+v", o)
			}
			if sc.Expect.Pass && (o.World.Page != "teleported" || o.Steps == 0) {
				t.Fatalf("did not reach the goal: %+v", o)
			}
			if sc.Perturbations.Transitions != nil && o.World.Transitions == 0 {
				t.Fatal("loading frames were not exercised")
			}
			if c := Compare(nil, r, 0.1); len(c.Failures) != 0 {
				t.Fatal(c.Failures)
			}
		})
	}
}

func nativeBenchPrerequisites(t *testing.T) (maaext.Runtime, sim.FaceFunc) {
	t.Helper()
	rt := maaext.DefaultRuntime()
	face, err := Prerequisites(rt, os.Getenv("ALICELOOP_TEST_CJK_FONT"))
	if errors.Is(err, ErrPrerequisite) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return rt, face
}
