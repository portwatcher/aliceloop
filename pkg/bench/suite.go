// Package bench scores AliceLoop on the simulator (pkg/bridge/sim):
// fixed scenarios with seeds, each a world under perturbations, run
// through the real engine (the run suite) or cooked by the dry run's
// scripted model or a real one, with machine-readable results that compare
// across commits (docs/bench.md). It measures outcomes; it never replays
// recorded input.
package bench

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
)

// SuiteFile is where the scenarios live in the repository.
const SuiteFile = "bench/suite.json"

// Suites.
const (
	SuiteRun     = "run"
	SuiteCookDry = "cook-dry"
	SuiteCook    = "cook"
)

// Recipes a scenario can run: the built-in menu chain and the patrol leg.
const (
	RecipeMenuChain = "menu_chain"
	RecipePatrol    = "patrol"
)

// Cook-dry expectations.
const (
	Verified   = "verified"
	Unverified = "unverified"
)

// Suite is the scenario file.
type Suite struct {
	Version   int        `json:"version"`
	Scenarios []Scenario `json:"scenarios"`
	// Digest is the file's SHA-256, so results say which suite ran.
	Digest string `json:"-"`
}

// Scenario is one world, its perturbations, the recipe run on it, the
// seeds and what must come out.
type Scenario struct {
	Name          string            `json:"name"`
	Description   string            `json:"description,omitempty"`
	World         string            `json:"world"`
	Recipe        string            `json:"recipe"`
	ClientSize    []int             `json:"client_size,omitempty"`
	Perturbations sim.Perturbations `json:"perturbations"`
	Seeds         Seeds             `json:"seeds"`
	Expect        Expect            `json:"expect"`
	// CookDry is what the dry run's scripted cook must end as on this
	// scenario; empty leaves the scenario out of the cook-dry suite.
	CookDry string `json:"cook_dry,omitempty"`
	Budget  Budget `json:"budget"`
}

// Expect is a run's expected outcome: Pass, or a failure at the node
// FailAt (a negative control, which proves the bench sees failures).
type Expect struct {
	Pass   bool   `json:"pass,omitempty"`
	FailAt string `json:"fail_at,omitempty"`
}

// Budget bounds one run: Steps (0 for none) is the most actions a pass
// may take; Timeout caps the entry.
type Budget struct {
	Steps   int      `json:"steps,omitempty"`
	Timeout Duration `json:"timeout"`
}

// Seeds is a count (seeds 1..n) or a list.
type Seeds []uint64

func (s *Seeds) UnmarshalJSON(b []byte) error {
	var n int
	if err := json.Unmarshal(b, &n); err == nil {
		if n < 1 || n > 100 {
			return errors.New("seeds must be a count within 1..100 or a list")
		}
		*s = SeedRange(n)
		return nil
	}
	var list []uint64
	if err := json.Unmarshal(b, &list); err != nil {
		return errors.New("seeds must be a count or a list of seeds")
	}
	*s = list
	return nil
}

// SeedRange is seeds 1..n.
func SeedRange(n int) Seeds {
	s := make(Seeds, n)
	for i := range s {
		s[i] = uint64(i + 1)
	}
	return s
}

// Duration is a time.Duration written as "2m".
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New(`a duration is a string such as "2m"`)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) { return json.Marshal(time.Duration(d).String()) }

var scenarioName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// LoadSuite reads a scenario file; unknown fields are errors, as in
// recipe.json.
func LoadSuite(path string) (Suite, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Suite{}, err
	}
	s, err := ParseSuite(raw)
	if err != nil {
		return s, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// ParseSuite decodes and validates a scenario file.
func ParseSuite(raw []byte) (Suite, error) {
	var s Suite
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	if dec.More() {
		return s, errors.New("trailing data after the suite")
	}
	sum := sha256.Sum256(raw)
	s.Digest = hex.EncodeToString(sum[:])
	return s, s.Validate()
}

// Validate checks every scenario.
func (s Suite) Validate() error {
	if s.Version != 1 {
		return fmt.Errorf("suite version %d (want 1)", s.Version)
	}
	if len(s.Scenarios) == 0 {
		return errors.New("the suite has no scenarios")
	}
	var errs []error
	seen := map[string]bool{}
	for i, sc := range s.Scenarios {
		if seen[sc.Name] {
			errs = append(errs, fmt.Errorf("scenario %q is listed twice", sc.Name))
		}
		seen[sc.Name] = true
		if err := sc.Validate(); err != nil {
			label := sc.Name
			if label == "" {
				label = "#" + strconv.Itoa(i+1)
			}
			errs = append(errs, fmt.Errorf("scenario %s: %w", label, err))
		}
	}
	return errors.Join(errs...)
}

// Validate checks one scenario.
func (sc Scenario) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !scenarioName.MatchString(sc.Name) {
		bad("name %q must be lowercase letters, digits, dots and dashes", sc.Name)
	}
	want := map[string]string{RecipeMenuChain: sim.WorldMenu, RecipePatrol: sim.WorldPatrol}[sc.Recipe]
	switch {
	case want == "":
		bad("unknown recipe %q (menu_chain or patrol)", sc.Recipe)
	case want != sc.World:
		bad("recipe %s runs on the %s world, not %q", sc.Recipe, want, sc.World)
	}
	if err := sc.Perturbations.Validate(sc.World); err != nil {
		errs = append(errs, err)
	}
	if len(sc.Seeds) == 0 {
		bad("no seeds")
	}
	if sc.Expect.Pass == (sc.Expect.FailAt != "") {
		bad("expect needs either pass or fail_at")
	}
	switch sc.CookDry {
	case "", Verified, Unverified:
	default:
		bad("cook_dry must be verified or unverified")
	}
	if sc.CookDry != "" && sc.Recipe != RecipeMenuChain {
		bad("the dry run's script cooks the menu chain only")
	}
	if len(sc.ClientSize) != 0 && (len(sc.ClientSize) != 2 || sc.ClientSize[0] < 1 || sc.ClientSize[1] < 1) {
		bad("client_size is [width, height]")
	}
	if d := time.Duration(sc.Budget.Timeout); d < 10*time.Second || d > 30*time.Minute {
		bad("budget.timeout must be within 10s..30m")
	}
	if sc.Budget.Steps < 0 {
		bad("budget.steps must not be negative")
	}
	return errors.Join(errs...)
}

// Select keeps the named scenarios, in the suite's order, and those of a
// suite: cook-dry takes the scenarios with a cook_dry expectation, cook
// the menu chain's that are expected to pass (a paid model is not spent
// on a negative control). An unknown name is an error.
func (s Suite) Select(suite string, names []string) ([]Scenario, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	var out []Scenario
	for _, sc := range s.Scenarios {
		if len(names) > 0 && !want[sc.Name] {
			continue
		}
		delete(want, sc.Name)
		switch {
		case suite == SuiteCookDry && sc.CookDry == "":
			continue
		case suite == SuiteCook && (sc.Recipe != RecipeMenuChain || !sc.Expect.Pass):
			continue
		}
		out = append(out, sc)
	}
	for n := range want {
		return nil, fmt.Errorf("no scenario %q in the suite", n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no scenario of the %s suite selected", suite)
	}
	return out, nil
}
