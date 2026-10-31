package bench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// Schema is the results file's version.
const Schema = 1

// Results is one bench run, written to bench/results/<UTC time>-<sha>.json.
type Results struct {
	Schema      int              `json:"schema"`
	Suite       string           `json:"suite"`
	Started     time.Time        `json:"started"`
	Ended       time.Time        `json:"ended"`
	Tool        Tool             `json:"tool"`
	Host        Host             `json:"host"`
	Maa         string           `json:"maa,omitempty"`
	SuiteFile   string           `json:"suite_file"`
	SuiteDigest string           `json:"suite_sha256"`
	Model       string           `json:"model,omitempty"`
	Scenarios   []ScenarioResult `json:"scenarios"`
}

// Tool is the AliceLoop that ran.
type Tool struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Dirty   bool   `json:"dirty,omitempty"`
	Go      string `json:"go"`
}

// Host is the machine it ran on.
type Host struct {
	Name string `json:"name"`
	OS   string `json:"os"`
	Arch string `json:"arch"`
	CPUs int    `json:"cpus"`
}

// ScenarioResult is every seed of one scenario.
type ScenarioResult struct {
	Name      string    `json:"name"`
	World     string    `json:"world"`
	Recipe    string    `json:"recipe"`
	Expect    Expect    `json:"expect"`
	CookDry   string    `json:"cook_dry,omitempty"`
	Outcomes  []Outcome `json:"outcomes"`
	Aggregate Aggregate `json:"aggregate"`
}

// Outcome is one seed: whether it passed (the run passed, or the cook
// ended verified, with the world at its goal and no trap tapped), where
// and why it failed, and what it took.
type Outcome struct {
	Seed       uint64  `json:"seed"`
	Passed     bool    `json:"passed"`
	AsExpected bool    `json:"as_expected"`
	FailAt     string  `json:"fail_at,omitempty"`
	Screen     string  `json:"screen,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	Steps      int     `json:"steps"`
	Events     int     `json:"events"`
	WallS      float64 `json:"wall_s"`
	Blockers   int     `json:"blockers"`
	TrapHits   int     `json:"trap_hits"`
	// Error is a run that could not be set up or recorded, which says
	// nothing about the engine.
	Error    string       `json:"error,omitempty"`
	Evidence string       `json:"evidence,omitempty"`
	World    sim.Record   `json:"world"`
	Cook     *CookOutcome `json:"cook,omitempty"`
}

// CookOutcome is a cook suite's seed.
type CookOutcome struct {
	Status    string  `json:"status"`
	Cap       string  `json:"cap,omitempty"`
	Reason    string  `json:"reason,omitempty"`
	Rounds    int     `json:"rounds"`
	ToolCalls int     `json:"tool_calls"`
	Inputs    int     `json:"inputs"`
	Refusals  int     `json:"refusals"`
	SpentUSD  float64 `json:"spent_usd"`
	Session   string  `json:"session,omitempty"`
}

// Aggregate summarizes a scenario's seeds; the medians are over every
// seed, passed or not.
type Aggregate struct {
	Runs        int     `json:"runs"`
	Passed      int     `json:"passed"`
	PassRate    float64 `json:"pass_rate"`
	MedianSteps float64 `json:"median_steps"`
	MedianWallS float64 `json:"median_wall_s"`
	TrapHits    int     `json:"trap_hits"`
	Unexpected  int     `json:"unexpected"`
	Errors      int     `json:"errors,omitempty"`
	SpentUSD    float64 `json:"spent_usd,omitempty"`
}

// Summarize fills the aggregate from the outcomes.
func (r *ScenarioResult) Summarize() {
	a := Aggregate{Runs: len(r.Outcomes)}
	var steps, wall []float64
	for _, o := range r.Outcomes {
		if o.Passed {
			a.Passed++
		}
		if !o.AsExpected {
			a.Unexpected++
		}
		if o.Error != "" {
			a.Errors++
		}
		if o.Cook != nil {
			a.SpentUSD += o.Cook.SpentUSD
		}
		a.TrapHits += o.TrapHits
		steps, wall = append(steps, float64(o.Steps)), append(wall, o.WallS)
	}
	if a.Runs > 0 {
		a.PassRate = round(float64(a.Passed)/float64(a.Runs), 3)
	}
	a.MedianSteps, a.MedianWallS = median(steps), round(median(wall), 2)
	r.Aggregate = a
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// Scenario is the named scenario's result, or nil.
func (r *Results) Scenario(name string) *ScenarioResult {
	for i := range r.Scenarios {
		if r.Scenarios[i].Name == name {
			return &r.Scenarios[i]
		}
	}
	return nil
}

// ExpectedFailures are the seeds that passed where a failure was
// expected: the bench no longer sees what its negative controls break.
func (r *Results) ExpectedFailures() []string {
	var out []string
	for _, sc := range r.Scenarios {
		for _, o := range sc.Outcomes {
			if !o.Passed {
				continue
			}
			if (r.Suite == SuiteRun && sc.Expect.FailAt != "") || (r.Suite == SuiteCookDry && sc.CookDry == Unverified) {
				out = append(out, fmt.Sprintf("%s seed %d passed but was expected to fail", sc.Name, o.Seed))
			}
		}
	}
	return out
}

// Write saves the results as indented JSON.
func (r *Results) Write(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

// ReadResults loads a results file, such as the baseline.
func ReadResults(path string) (*Results, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Results
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.Schema != Schema {
		return nil, fmt.Errorf("%s: results schema %d (want %d)", path, r.Schema, Schema)
	}
	return &r, nil
}

// Row compares one scenario with the baseline.
type Row struct {
	Name           string
	Base           *Aggregate
	Now            Aggregate
	Regressed      bool
	ExpectedFailed bool
}

// Comparison is the current results against a baseline.
type Comparison struct {
	Tolerance float64
	Rows      []Row
	// Failures are why the bench fails: a pass rate below the baseline's
	// minus the tolerance, or an expected failure that passed.
	Failures []string
}

// Compare checks the current results against base (nil compares nothing
// and only checks the expected failures). A scenario missing from the
// baseline is new and cannot regress.
func Compare(base, now *Results, tolerance float64) Comparison {
	c := Comparison{Tolerance: tolerance}
	if base != nil && base.Suite != now.Suite {
		c.Failures = append(c.Failures, fmt.Sprintf("the baseline is a %s suite, these results %s", base.Suite, now.Suite))
		base = nil
	}
	for _, sc := range now.Scenarios {
		row := Row{Name: sc.Name, Now: sc.Aggregate}
		if base != nil {
			if b := base.Scenario(sc.Name); b != nil {
				row.Base = &b.Aggregate
				// A float tolerance must not turn 0.667 - 0.667 into a
				// regression: compare at the results' own precision.
				if round(sc.Aggregate.PassRate, 3) < round(b.Aggregate.PassRate-tolerance, 3) {
					row.Regressed = true
					c.Failures = append(c.Failures, fmt.Sprintf("%s: pass rate %.3f, baseline %.3f minus tolerance %.2f", sc.Name, sc.Aggregate.PassRate, b.Aggregate.PassRate, tolerance))
				}
			}
		}
		c.Rows = append(c.Rows, row)
	}
	for _, f := range now.ExpectedFailures() {
		name, _, _ := strings.Cut(f, " ")
		for i := range c.Rows {
			if c.Rows[i].Name == name {
				c.Rows[i].ExpectedFailed = true
			}
		}
		c.Failures = append(c.Failures, f)
	}
	return c
}

// Markdown prints the results as a table, with the baseline's pass rate
// and medians when there is one.
func (c Comparison) Markdown(w io.Writer, now *Results) {
	cook := now.Suite != SuiteRun
	expectCol := "expect"
	fmt.Fprintf(w, "| scenario | world | %s | passed | pass rate | median steps | median wall s | traps | unexpected | baseline rate | baseline steps | baseline wall s | |\n", expectCol)
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, row := range c.Rows {
		sc := now.Scenario(row.Name)
		expect := "pass"
		switch {
		case cook && sc.CookDry != "":
			expect = sc.CookDry
		case cook:
			expect = Verified
		case sc.Expect.FailAt != "":
			expect = "fail at " + sc.Expect.FailAt
		}
		a := row.Now
		baseRate, baseSteps, baseWall := "–", "–", "–"
		if b := row.Base; b != nil {
			baseRate, baseSteps, baseWall = fmt.Sprintf("%.2f", b.PassRate), fmt.Sprintf("%g", b.MedianSteps), fmt.Sprintf("%.1f", b.MedianWallS)
		}
		mark := ""
		switch {
		case row.Regressed:
			mark = "REGRESSED"
		case row.ExpectedFailed:
			mark = "EXPECTED FAILURE PASSED"
		case a.Errors > 0:
			mark = fmt.Sprintf("%d errors", a.Errors)
		}
		fmt.Fprintf(w, "| %s | %s | %s | %d/%d | %.2f | %g | %.1f | %d | %d | %s | %s | %s | %s |\n",
			row.Name, sc.World, expect, a.Passed, a.Runs, a.PassRate, a.MedianSteps, a.MedianWallS, a.TrapHits, a.Unexpected, baseRate, baseSteps, baseWall, mark)
	}
}
