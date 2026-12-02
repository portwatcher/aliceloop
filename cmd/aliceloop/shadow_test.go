package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/rehearse"
	"github.com/portwatcher/aliceloop/pkg/state"
)

type stills struct{ n, max int }

func (s *stills) Next(ctx context.Context) (image.Image, float64, string, error) {
	s.n++
	if s.n > s.max {
		return nil, 0, "", context.Canceled
	}
	return image.NewRGBA(image.Rect(0, 0, 64, 36)), 0, "", nil
}

// A shadow run decides every frame the window gives, records the state
// beside each decision, saves frames on its own clock, and sends nothing.
func TestShadowLoopDecidesAndRecordsTheState(t *testing.T) {
	r := recipe.MenuChain()
	plan, err := rehearse.NewPlan(r, r.Entry)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(out, "frames"), 0o755); err != nil {
		t.Fatal(err)
	}
	test := func(_ context.Context, _ image.Image, names []string) ([]rehearse.Result, error) {
		rs := make([]rehearse.Result, len(names))
		for i, n := range names {
			rs[i] = rehearse.Result{Node: n, Hit: i == 0}
		}
		return rs, nil
	}
	frames := 0
	observe := func(_ context.Context, _ image.Image, d *rehearse.Decision) error {
		frames++
		d.Facts = map[string]string{"ui.screen": "world"}
		d.Readings = map[string]state.Raw{"hud": {Hit: true, Text: "767/767"}}
		return nil
	}
	var log bytes.Buffer
	ds, err := shadowLoop(context.Background(), plan, &stills{max: 5}, image.Pt(64, 36), test, observe, time.Now(), 0.0001, out, func() bool { return false }, &log)
	if err == nil || len(ds) != 5 || frames != 5 {
		t.Fatalf("%d decisions, %d observed, err %v", len(ds), frames, err)
	}
	if ds[0].State != plan.Candidates[0].Node || ds[0].Facts["ui.screen"] != "world" || ds[0].Frame == "" {
		t.Fatalf("%+v", ds[0])
	}
	raw, err := os.ReadFile(filepath.Join(out, "decisions.jsonl"))
	if err != nil || bytes.Count(raw, []byte("\n")) != 5 {
		t.Fatalf("%v %s", err, raw)
	}
	var d rehearse.Decision
	if err := json.Unmarshal(bytes.SplitN(raw, []byte("\n"), 2)[0], &d); err != nil || d.Readings["hud"].Text != "767/767" {
		t.Fatalf("%v %+v", err, d)
	}
	path, err := writeStateReport(out, ds)
	if err != nil || path == "" {
		t.Fatalf("%q %v", path, err)
	}
}
