package loop

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestEscalationShowsTheStageReferenceToThePlanner(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	frame := filepath.Join(t.TempDir(), "000003.png")
	if err := os.WriteFile(frame, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var images int
	var expected string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(req.Body).Decode(&in)
		for _, p := range in.Messages[1].Content.([]any) {
			m := p.(map[string]any)
			if m["type"] == "image_url" {
				images++
			}
			if text, _ := m["text"].(string); strings.Contains(text, "Expected at this stage") {
				expected = text
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reason":"turn back","needs_user":false,"steps":[{"action":"key_tap","key":"ESC"}]}`}}}})
	}))
	defer srv.Close()
	r := menuRecipe(&recipe.Escalation{NoChangeRepeats: 2, MaxPerStage: 1})
	r.Stages[0].Reference = &recipe.Reference{Frame: frame, Readings: map[string]string{"status": "done"}, Note: "the confirm button is highlighted"}
	d := &screenDriver{Driver: sim.New(nil, 4), status: func() string { return "menu" }}
	res, err := (&Engine{Recipe: r, Driver: d, Decider: decider.RuleHeuristicDecider{}, Planner: &planner.Planner{BaseURL: srv.URL, Model: "local"}, MaxTicks: 30}).Run(context.Background())
	if res.Recoveries != 1 || err == nil {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if images != 2 || !strings.Contains(expected, "status=done") || !strings.Contains(expected, "confirm button") {
		t.Fatalf("planner saw images=%d expected=%q", images, expected)
	}
}

func TestBlockedWalkIsNoticedWhileTheHoldIsStillRunning(t *testing.T) {
	r := worldRecipe()
	r.Perception.TickIntervalMS = 40
	for i := range r.Choices {
		if r.Choices[i].ID == "walk" {
			r.Choices[i].Steps = []recipe.Step{{Action: "key_down", Key: "W"}, {Action: "wait", DurationMS: 1500}, {Action: "key_up", Key: "W"}}
		}
	}
	d := &screenDriver{Driver: sim.New(nil, 4)}
	jumped := false
	var jumpedAt time.Duration
	start := time.Now()
	d.status = func() string {
		if jumped {
			return "F 合成"
		}
		return ""
	}
	drv := &stuckDriver{screenDriver: d, onJump: func() {
		if !jumped {
			jumped = true
			jumpedAt = time.Since(start)
		}
	}}
	res, err := (&Engine{Recipe: r, Driver: drv, Decider: decider.RuleHeuristicDecider{}, Realtime: true, MaxTicks: 20}).Run(context.Background())
	if err != nil || !res.Completed || res.Reflexes != 1 {
		t.Fatalf("res=%+v err=%v keys=%v", res, err, d.keys)
	}
	// The 1500ms hold never finished: the still frames sampled between its
	// steps marked the actor stuck and the reflex interrupted the macro.
	if jumpedAt > 1200*time.Millisecond {
		t.Fatalf("jump came after the hold would have ended: %v", jumpedAt)
	}
}
