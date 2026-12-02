package main

import (
	"testing"
	"time"
)

func TestRunParsesFlagsAnywhere(t *testing.T) {
	o, err := parseRun([]string{"--entry", "Start:30s", "game.exe", "--stop-on-blocker=false", "examples/zzz_daily", "--launch-timeout", "90s"})
	if err != nil {
		t.Fatal(err)
	}
	if o.game != "game.exe" || o.recipe != "examples/zzz_daily" || o.stopOnBlocker ||
		o.launchTimeout != 90*time.Second || len(o.entries) != 1 {
		t.Fatalf("options %+v", o)
	}
	o, err = parseRun([]string{"-", "zzz_daily"})
	if err != nil || o.game != "-" || !o.stopOnBlocker || o.launchTimeout != 3*time.Minute || o.options().NoSelfCalibrate {
		t.Fatalf("defaults %+v %v", o, err)
	}
	if o, err = parseRun([]string{"-", "aion2_main_quest", "--self-calibrate=false"}); err != nil || !o.options().NoSelfCalibrate {
		t.Fatalf("--self-calibrate=false: %+v %v", o, err)
	}
	for _, args := range [][]string{{"zzz_daily"}, {"-", "a", "b"}, {"-", "a", "--controller", "maa"}, {"-", "a", "--launch-timeout", "0s"}, {"-", "a", "--window", "x"}} {
		if _, err := parseRun(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
