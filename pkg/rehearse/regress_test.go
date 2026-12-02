package rehearse

import (
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/state"
)

func stateRecipe() recipe.Recipe {
	eq := func(f, v string) *state.Params { return &state.Params{When: state.Cond{Field: f, Eq: &v}} }
	return recipe.Recipe{
		State: &state.Spec{Fields: []state.FieldSpec{{Name: "ui.screen", Type: state.TypeEnum, From: "scr"}, {Name: "task.verb", Type: state.TypeEnum, From: "trk"}}},
		Nodes: []recipe.Node{
			{Name: "Q.Talk", Recognition: recipe.Recognition{Type: node.State, State: eq("ui.screen", "dialogue")}},
			{Name: "Q.Go", Recognition: recipe.Recognition{Type: node.State, State: eq("task.verb", "go")}},
		}}
}

// A wrong decision is traced to the field its candidates' conditions name
// when that field is wrong, to the decision otherwise; a right decision on
// a wrong field is a latent fact miss; a baseline says what broke.
func TestCompareAttributesEachMissToItsLayer(t *testing.T) {
	set := []Labeled{
		{Frame: "a", Decisions: []string{"Q.Talk"}, Facts: map[string][]string{"ui.screen": {"dialogue"}}},
		{Frame: "b", Decisions: []string{"Q.Talk"}, Facts: map[string][]string{"ui.screen": {"dialogue"}}},
		{Frame: "c", Decisions: []string{"Q.Go"}, Facts: map[string][]string{"task.verb": {"go"}}},
		{Frame: "d", Decisions: []string{"Q.Go"}, Facts: map[string][]string{"task.verb": {"go"}, "ui.screen": {"world"}}},
	}
	decisions := []Decision{
		{State: "Q.Talk", Facts: map[string]string{"ui.screen": "dialogue"}},
		{State: "Q.Go", Facts: map[string]string{"ui.screen": "world"}, Readings: map[string]state.Raw{"scr": {Text: "767/767"}}},
		{State: "", Facts: map[string]string{"task.verb": "go"}},
		{State: "Q.Go", Facts: map[string]string{"task.verb": "go", "ui.screen": "menu"}},
	}
	before := &Regression{Misses: []Miss{{Frame: "c", Layer: "decision"}}}
	g, err := Compare(set, decisions, stateRecipe(), before)
	if err != nil {
		t.Fatal(err)
	}
	if g.Decisions.Right != 2 || g.Decisions.Of != 4 || len(g.Misses) != 3 {
		t.Fatalf("%+v", g)
	}
	byFrame := map[string]Miss{}
	for _, m := range g.Misses {
		byFrame[m.Frame] = m
	}
	if m := byFrame["b"]; m.Layer != "state" || !strings.Contains(m.Fields["ui.screen"], `reading scr: "767/767"`) {
		t.Errorf("b: %+v", m)
	}
	if m := byFrame["c"]; m.Layer != "decision" || len(m.Fields) != 0 {
		t.Errorf("c: %+v", m)
	}
	if m := byFrame["d"]; m.Layer != "fact" {
		t.Errorf("d: %+v", m)
	}
	if len(g.Broken) != 1 || g.Broken[0] != "b" || g.Pass(0.5) {
		t.Errorf("broken %v, pass %v", g.Broken, g.Pass(0.5))
	}
	var b strings.Builder
	if err := g.WriteMarkdown(&b, "test", 0.97); err != nil || !strings.Contains(b.String(), "**fails**") {
		t.Fatalf("%v %s", err, b.String())
	}
}
