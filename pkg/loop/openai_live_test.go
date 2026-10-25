package loop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/blackboard"
	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/decider"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/spend"
	"github.com/portwatcher/aliceloop/pkg/transport"
	"gopkg.in/yaml.v3"
)

// Explicit opt-in: ordinary tests never need a network connection or API key.
// This exercises real configured adapters without connecting to a game/device.
func TestLiveOpenAIDecisionsAndAstra(t *testing.T) {
	if os.Getenv("ALICELOOP_LIVE_OPENAI") != "1" {
		t.Skip("set ALICELOOP_LIVE_OPENAI=1 to enable paid API checks")
	}
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.DecisionProvider != "openai_decisions" || c.Model != "gpt-6-astra" || c.LLMAPI != "responses" {
		t.Fatal("live check requires the requested Decisions/Astra configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if c.BudgetUSD <= 0 {
		t.Fatal("live check requires a positive budget_usd or ALICELOOP_BUDGET_USD")
	}
	ledger, err := c.SpendLedgerPath()
	if err != nil {
		t.Fatal(err)
	}
	guard, err := spend.Open(ledger, c.BudgetUSD)
	if err != nil {
		t.Fatal(err)
	}
	ctx = transport.WithSpendGuard(ctx, guard)
	defer func() {
		reportCtx, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if snapshot, err := guard.Snapshot(reportCtx); err != nil {
			t.Error(err)
		} else {
			t.Log(snapshot.String())
		}
	}()
	// These observations differ in wording and ordering; IDs deliberately have
	// no built-in heuristic meaning. This is a small smoke check, not a benchmark.
	cases := []struct{ menu, rules, want string }{
		{"套餐甲 仅恢复生命；套餐乙 提供体力。今日生命已满，目标消耗体力。", "Choose the coffee that provides stamina for today's battery task.", "b"},
		{"当前推荐上架：套餐甲。套餐乙需要手动逐项挑选。", "Prefer the recommended shelf; use manual selection only when no recommendation exists.", "a"},
	}
	report := []map[string]any{}
	f := NewDecider(c, func(err error) { t.Errorf("live decision fell back: %v", err) }).(decider.Fallback)
	d := f.Primary.(decider.OpenAIDecisionsDecider)
	simulated := sim.New(nil, 4)
	if err := simulated.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer simulated.Close()
	for _, tc := range cases {
		var usage transport.Usage
		d.OnUsage = func(u transport.Usage) { usage = u }
		state, _ := json.Marshal(blackboard.WorldState{ROIReadings: map[string]string{"menu": tc.menu}})
		_, frame, err := simulated.Screencap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		scores, err := d.RankVisualChoices(ctx, string(state), tc.rules, []recipe.Choice{{ID: "a", Description: "Choose 套餐甲"}, {ID: "b", Description: "Choose 套餐乙"}}, frame)
		if err != nil {
			t.Fatal(err)
		}
		if scores[0].ChoiceID != tc.want {
			t.Fatalf("decision winner=%s wanted=%s", scores[0].ChoiceID, tc.want)
		}
		entry := map[string]any{"api": "decisions", "model": c.DecisionModel, "milliseconds": time.Since(start).Milliseconds(), "usage": usage, "winner": scores[0].ChoiceID, "images": c.DecisionImages}
		report = append(report, entry)
		t.Logf("live decision: %+v", entry)
	}
	base, err := recipe.Load("../../examples/gacha_daily.alice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p := NewPlanner(c)
	// The smoke check keeps its documented request count; searches are not part of it.
	p.WebSearch = false
	var usage transport.Usage
	p.OnUsage = func(u transport.Usage) { usage = u }
	start := time.Now()
	r, err := p.CompileWithOptions(ctx, "Preserve every existing action, target, task, goal, and navigation setting. Only add a new choice charged_input: hold LMB for 1200 ms, then hold E for 900 ms. Both durations use exact timing. Do not add observations or change any existing choice.", planner.CompileOptions{BaseRecipe: base})
	if err != nil {
		t.Fatal(err)
	}
	var charge *recipe.Choice
	for i := range r.Choices {
		if r.Choices[i].ID == "charged_input" {
			charge = &r.Choices[i]
		}
	}
	if charge == nil || len(charge.Steps) != 2 || charge.Steps[0].Action != "mouse_hold" || charge.Steps[0].Key != "LMB" || charge.Steps[0].DurationMS != 1200 || charge.Steps[1].Action != "key_hold" || charge.Steps[1].Key != "E" || charge.Steps[1].DurationMS != 900 || charge.Steps[0].Timing != "exact" || charge.Steps[1].Timing != "exact" {
		t.Fatal("live compiler lost requested hold semantics")
	}
	entry := map[string]any{"api": "responses", "model": c.Model, "milliseconds": time.Since(start).Milliseconds(), "usage": usage, "compiled_choice": "charged_input"}
	report = append(report, entry)
	t.Logf("live compile: %+v", entry)
	if output := os.Getenv("ALICELOOP_LIVE_REPORT_DIR"); output != "" {
		if err := os.MkdirAll(output, 0700); err != nil {
			t.Fatal(err)
		}
		data, _ := json.MarshalIndent(report, "", "  ")
		if err := os.WriteFile(filepath.Join(output, "openai-live-acceptance.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		data, err = yaml.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(output, "astra-compiled.alice.yaml"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
