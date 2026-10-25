package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/config"
	"github.com/portwatcher/aliceloop/pkg/planner"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func runMenu(t *testing.T, r *recipe.Recipe, m *sim.Menu, maxTicks int, setup func(*Engine)) (Result, error) {
	t.Helper()
	result, _, err := runScenario(context.Background(), io.Discard, "menu", r, m, maxTicks, setup, nil)
	return result, err
}

// TestUIGoalWithoutPath ranks every text block offline against the goal:
// the label sharing the most of the goal wins, and a header repeating the
// label just tapped loses to the next step.
func TestUIGoalWithoutPath(t *testing.T) {
	r := MenuChainRecipe()
	r.Stages[0].UI.Path = nil
	m := sim.GenshinMenu()
	m.Page = "character"
	result, err := runMenu(t, r, m, 12, nil)
	visits, _ := m.Visits()
	if err != nil || !result.Completed || strings.Join(visits, ",") != "main,artifacts,recommend,source,teleported" {
		t.Fatalf("result=%+v err=%v pages=%v", result, err, visits)
	}
}

// TestUIDecisionsRanksScreenText sends the candidates to OpenAI Decisions
// when no path is declared. The fake model reads the candidate
// descriptions and the goal in the state, as a real one would.
func TestUIDecisionsRanksScreenText(t *testing.T) {
	chain := []string{"角色", "圣遗物", "圣遗物推荐", "来源", "传送"}
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body struct {
			Input []struct {
				Content json.RawMessage `json:"content"`
			} `json:"input"`
			Questions []struct {
				Choices []struct{ Value, Description string } `json:"choices"`
			} `json:"questions"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Questions) != 1 || len(body.Input) != 2 {
			t.Errorf("decision request: %v", err)
			return
		}
		if !strings.Contains(string(body.Input[1].Content), `"goal":"打开桑多涅推荐圣遗物的来源并传送到秘境"`) {
			t.Errorf("state lacks the UI goal: %s", body.Input[1].Content)
		}
		want := chain[min(calls, len(chain)-1)]
		calls++
		var probs []map[string]any
		chosen := ""
		for _, c := range body.Questions[0].Choices {
			p := 0.0
			if chosen == "" && strings.Contains(c.Description, `"`+want+`"`) {
				chosen, p = c.Value, 1
			}
			probs = append(probs, map[string]any{"value": c.Value, "probability": p})
		}
		json.NewEncoder(w).Encode(map[string]any{"answers": []any{map[string]any{"type": "choice", "name": "action", "choice": chosen, "probabilities": probs}}})
	}))
	defer s.Close()
	r := MenuChainRecipe()
	r.Stages[0].UI.Path = nil
	m := sim.GenshinMenu()
	d := NewDecider(config.Config{BaseURL: s.URL, DecisionProvider: "openai_decisions", DecisionModel: "gpt-6-luna"}, func(err error) { t.Errorf("fallback: %v", err) })
	result, err := runMenu(t, r, m, 12, func(e *Engine) { e.Decider = d })
	visits, _ := m.Visits()
	if err != nil || !result.Completed || calls != 5 || strings.Join(visits, ",") != "main,character,artifacts,recommend,source,teleported" {
		t.Fatalf("result=%+v err=%v calls=%d pages=%v", result, err, calls, visits)
	}
}

// TestUIWithoutCandidatesEscalatesWithTheScreenshot hands a screen with no
// text to the planner, which sees the frame and stops for the user.
func TestUIWithoutCandidatesEscalatesWithTheScreenshot(t *testing.T) {
	sawImage := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		sawImage = strings.Contains(string(b), "data:image/png;base64,") && strings.Contains(string(b), "no UI candidate on screen")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"reason":"loading screen without controls","needs_user":true,"steps":[]}`}}}})
	}))
	defer s.Close()
	m := sim.NewMenu(map[string][]sim.MenuButton{"loading": {{Text: "补充树脂", X: 40, Y: 40, To: "spent"}}}, "loading")
	r := MenuChainRecipe()
	r.Stages[0].UI.Path = nil
	_, err := runMenu(t, r, m, 5, func(e *Engine) { e.Planner = &planner.Planner{BaseURL: s.URL, Model: "local"} })
	if err == nil || !strings.Contains(err.Error(), "user action required") || !sawImage {
		t.Fatalf("err=%v planner saw screenshot=%t", err, sawImage)
	}
	if visits, _ := m.Visits(); len(visits) != 1 {
		t.Fatalf("an avoided label was tapped: %v", visits)
	}
}

// TestUIRepeatedTapWithoutChangeEscalates stops tapping a label that does
// nothing: through the recipe's no_change_repeats when configured, and after
// three taps on an unchanged screen otherwise.
func TestUIRepeatedTapWithoutChangeEscalates(t *testing.T) {
	for _, configured := range []bool{true, false} {
		r := MenuChainRecipe()
		want := "no observable change after 3 executions of ui_tap:传送"
		if !configured {
			r.Escalation = nil
			want = `no progress after 3 UI actions on the same screen`
		}
		m := sim.NewMenu(map[string][]sim.MenuButton{"source": {{Text: "来源", X: 40, Y: 20}, {Text: "传送", X: 300, Y: 200}}}, "source")
		_, err := runMenu(t, r, m, 10, nil)
		if _, taps := m.Visits(); err == nil || !strings.Contains(err.Error(), want) || taps != 3 {
			t.Fatalf("configured=%t err=%v taps=%d", configured, err, taps)
		}
	}
}

func TestUIValidation(t *testing.T) {
	r := MenuChainRecipe()
	r.Stages[0].Until = nil
	if r.Validate() == nil {
		t.Error("a UI stage without until accepted")
	}
	r = MenuChainRecipe()
	r.Perception.ROIs["other"] = recipe.ROI{Rect: [4]float64{0, 0, 1, 1}, Type: "screen_text"}
	if r.Validate() == nil {
		t.Error("ambiguous screen_text ROI accepted")
	}
	r.Stages[0].UI.ROI = "other"
	if err := r.Validate(); err != nil {
		t.Errorf("named screen_text ROI rejected: %v", err)
	}
	r = MenuChainRecipe()
	r.Stages = append(r.Stages, recipe.Stage{ID: "plain"})
	if r.Validate() == nil {
		t.Error("a recipe with an ordinary stage and no choices accepted")
	}
}

// Dense inventories may expose dozens of item counts before a footer action.
// The local known path sees every OCR block even though model ranking is capped.
func TestUIPathBeyondRankingLimitStillHonorsAvoid(t *testing.T) {
	var buttons []sim.MenuButton
	for i := 0; i < maxUICandidates+5; i++ {
		buttons = append(buttons, sim.MenuButton{Text: fmt.Sprintf("item %d", i), X: 20 + i%5*110, Y: 20 + i/5*30})
	}
	buttons = append(buttons,
		sim.MenuButton{Text: "传送", X: 400, Y: 300, To: "teleported"},
		sim.MenuButton{Text: "补充树脂", X: 20, Y: 300, To: "spent"},
	)
	m := sim.NewMenu(map[string][]sim.MenuButton{
		"source":     buttons,
		"teleported": {{Text: "秘境门前", X: 280, Y: 160}},
		"spent":      {{Text: "原石已消耗", X: 280, Y: 160}},
	}, "source")
	r := MenuChainRecipe()
	// The forbidden item is later in the path and would win if avoid were
	// applied only after local path selection.
	r.Stages[0].UI.Path = []string{"传送", "补充树脂"}
	result, err := runMenu(t, r, m, 4, nil)
	visits, taps := m.Visits()
	if err != nil || !result.Completed || taps != 1 || strings.Join(visits, ",") != "source,teleported" {
		t.Fatalf("result=%+v err=%v taps=%d pages=%v", result, err, taps, visits)
	}
}
