package node

import (
	"errors"
	"testing"
)

type absentObserver struct {
	hit map[string]bool
	err error
}

func (o absentObserver) Observe(name string) (Observation, error) {
	if o.err != nil {
		return Observation{}, o.err
	}
	return Observation{Hit: o.hit[name]}, nil
}

func TestAbsentHitsOnlyWhenTheNodeMisses(t *testing.T) {
	p := AbsentParams{Node: "Read.AutoExit"}
	if hit, _, err := p.Hit(absentObserver{hit: map[string]bool{"Read.AutoExit": true}}); err != nil || hit {
		t.Fatalf("present node: hit %v err %v", hit, err)
	}
	if hit, _, err := p.Hit(absentObserver{hit: map[string]bool{}}); err != nil || !hit {
		t.Fatalf("missing node: hit %v err %v", hit, err)
	}
	// An observation error is not an absence.
	if hit, _, err := p.Hit(absentObserver{err: errors.New("no such node")}); err == nil || hit {
		t.Fatalf("error: hit %v err %v", hit, err)
	}
	if err := (AbsentParams{}).Validate(); err == nil {
		t.Fatal("an empty node must be refused")
	}
}

func TestRescansAreBounded(t *testing.T) {
	key := 27
	base := RequireParams{Readings: []Reading{{Name: "page", Node: "Read.Page", Kind: KindText}}, Key: &key}
	base.When.ROI, base.When.Contains = "page", "x"
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	if base.RescanCount() != DefaultRescans {
		t.Fatalf("default rescans %d", base.RescanCount())
	}
	for _, n := range []int{0, MaxRescans} {
		p := base
		p.Rescans = &n
		if err := p.Validate(); err != nil || p.RescanCount() != n {
			t.Fatalf("rescans %d: %v", n, err)
		}
	}
	for _, n := range []int{-1, MaxRescans + 1} {
		p := base
		p.Rescans = &n
		if err := p.Validate(); err == nil {
			t.Fatalf("rescans %d accepted", n)
		}
	}
}
