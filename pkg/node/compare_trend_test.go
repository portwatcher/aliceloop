package node

import (
	"strings"
	"testing"
	"time"
)

// Health below its maximum may be regenerating or falling under attack:
// the previous mode hits only on the fall.
func TestComparePreviousHitsWhenTheNumberFell(t *testing.T) {
	p := CompareParams{Left: Reading{Name: "hp", Node: "Hp.Cur", Kind: KindNumber}, Op: "lt", Previous: &Previous{WithinMS: 5000}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	var tr Trend
	at := time.Unix(100, 0)
	step := func(sec float64, v string) (bool, string) {
		t.Helper()
		hit, against, err := tr.Observe("MQ.Defend", p, v, at.Add(time.Duration(sec*float64(time.Second))))
		if err != nil {
			t.Fatal(err)
		}
		return hit, against
	}
	if hit, _ := step(0, "700"); hit {
		t.Fatal("a first reading has nothing to compare with")
	}
	// regenerating: every pass reads more
	for i, v := range []string{"720", "745", "770"} {
		if hit, _ := step(float64(1+i), v); hit {
			t.Fatalf("regenerating to %s hit", v)
		}
	}
	// hit while regenerating: below the highest of the last five seconds
	if hit, against := step(4, "760"); !hit || against != "770" {
		t.Fatalf("a fall from 770 to 760: hit %v against %s", hit, against)
	}
	// the fall is still within the window on the next pass, even when it rose a little since
	if hit, _ := step(5, "765"); !hit {
		t.Fatal("still below 770 a second later")
	}
	// after the window, the old high is forgotten
	if hit, _ := step(11, "765"); hit {
		t.Fatal("a reading six seconds after the last one hit")
	}
	if _, _, err := tr.Observe("MQ.Defend", p, "7/9", at); err == nil {
		t.Fatal("a reading that is no number was accepted")
	}
}

func TestComparePreviousIsChecked(t *testing.T) {
	left := Reading{Name: "hp", Node: "Hp.Cur", Kind: KindNumber}
	for want, p := range map[string]CompareParams{
		"lt (fell) or gt": {Left: left, Op: "eq", Previous: &Previous{WithinMS: 1000}},
		"within_ms":       {Left: left, Op: "lt", Previous: &Previous{WithinMS: 10}},
		"exactly one":     {Left: left, Op: "lt", Value: "3", Previous: &Previous{WithinMS: 1000}},
	} {
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}
