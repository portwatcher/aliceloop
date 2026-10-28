package maaext

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/portwatcher/aliceloop/pkg/cond"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/evidence"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
	"github.com/portwatcher/aliceloop/pkg/resolver"
)

// shop is a one-purchase store: 原石 1600, a price of 160, a 购买 button.
// after is the balance the receipt page shows.
func shop(after string) *sim.Menu {
	return sim.NewMenu(map[string][]sim.MenuButton{
		"shop":   {{Text: "原石", X: 40, Y: 40}, {Text: "1600", X: 200, Y: 40}, {Text: "单价", X: 40, Y: 120}, {Text: "160", X: 200, Y: 120}, {Text: "购买", X: 300, Y: 300, To: "bought"}},
		"bought": {{Text: "原石", X: 40, Y: 40}, {Text: after, X: 200, Y: 40}, {Text: "购买成功", X: 280, Y: 200}},
	}, "shop")
}

func shopRecipe() recipe.Recipe {
	five := 5000
	gems := node.Reading{Name: "gems", Node: "Read.Gems", Kind: node.KindNumber}
	price := node.Reading{Name: "price", Node: "Read.Price", Kind: node.KindNumber}
	number := func(name string, roi [4]int) recipe.Node {
		return recipe.Node{Name: name, Recognition: recipe.Recognition{Type: recipe.OCR, ROI: &roi, OCR: &recipe.OCRParams{Expected: []string{`^[0-9]+$`}}}, Action: recipe.Action{Type: recipe.DoNothing}}
	}
	return recipe.Recipe{Version: recipe.Version, Name: "shop", Game: recipe.Game{ID: "simulator", Title: "simulator store", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows}, Entry: "Start", Avoid: []string{"充值"},
		Nodes: []recipe.Node{
			{Name: "Start", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.DoNothing}, Next: []recipe.Ref{{Node: "Snap"}}, TimeoutMS: &five},
			{Name: "Snap", Recognition: recipe.Recognition{Type: node.Compare, Compare: &node.CompareParams{Left: gems, Op: "gte", Right: &price}},
				Action: recipe.Action{Type: node.Snapshot, Snapshot: &node.SnapshotParams{ID: "before", Readings: []node.Reading{gems, price}}}, Next: []recipe.Ref{{Node: "Buy"}}, TimeoutMS: &five},
			{Name: "Buy", Recognition: recipe.Recognition{Type: recipe.DirectHit},
				Action: recipe.Action{Type: node.Require, Require: &node.RequireParams{
					Readings: []node.Reading{{Name: "page", Node: "Read.Page", Kind: node.KindText}, {Name: "buy", Node: "Find.Buy", Kind: node.KindText}},
					When:     cond.Condition{All: []cond.Condition{{ROI: "page", Contains: "单价"}, {ROI: "buy", Equals: "购买"}}}, Click: "buy"}},
				Next: []recipe.Ref{{Node: "Verify"}}, TimeoutMS: &five},
			{Name: "Verify", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{"^购买成功$"}}},
				Action: recipe.Action{Type: node.VerifyDelta, VerifyDelta: &node.VerifyDeltaParams{Readings: []node.Reading{gems},
					Checks: []cond.NumericDelta{{Snapshot: "before", ROI: "gems", Equals: cond.NumericChange{AmountROI: "price", Sign: -1}}}}}},
			number("Read.Gems", [4]int{150, 25, 140, 50}),
			number("Read.Price", [4]int{150, 105, 140, 50}),
			{Name: "Read.Page", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{}}, Action: recipe.Action{Type: recipe.DoNothing}},
			{Name: "Find.Buy", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{"^购买$"}}}, Action: recipe.Action{Type: recipe.DoNothing}},
		}}
}

func runShop(t *testing.T, after string) (TaskRecord, error, map[string]int, []string) {
	t.Helper()
	run, err := evidence.Open(t.TempDir(), "shop", evidence.NewRunID(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	rt := testRuntime(t, run.MaaLogDir())
	m := shop(after)
	m.Face = cjkFace(t, 20)
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := shopRecipe().Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := Open(SessionOptions{Runtime: rt, Resources: []string{dir}, Custom: &DriverController{Driver: m, Ctx: ctx},
		Components: &Components{Navigation: loaded, Resolvers: resolver.Chain{Last: resolver.Stop{}}}, Recorder: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	task, runErr := s.Run(ctx, loaded.Entry)
	visits, _ := m.Visits()
	return task, runErr, eventKinds(t, run.Dir), visits
}

func TestSpendingNodesVerifyTheExactChangeThroughMaa(t *testing.T) {
	task, err, kinds, visits := runShop(t, "1440")
	if err != nil || !task.Success || !slices.Equal(visits, []string{"shop", "bought"}) {
		t.Fatalf("purchase: %v %+v visits %v kinds %v", err, task, visits, kinds)
	}
	for _, want := range []string{"AliceCompare:ok", "AliceSnapshot:ok", "AliceRequire:ok", "AliceVerifyDelta:ok"} {
		if kinds[want] == 0 {
			t.Errorf("no %s; saw %v", want, kinds)
		}
	}
	// A receipt whose balance moved by the wrong amount fails closed.
	task, err, kinds, _ = runShop(t, "1460")
	if err == nil || task.Success || kinds["AliceVerifyDelta:fail"] == 0 || kinds["AliceVerifyDelta:ok"] != 0 {
		t.Fatalf("mismatch was accepted: %v %+v %v", err, task, kinds)
	}
}
