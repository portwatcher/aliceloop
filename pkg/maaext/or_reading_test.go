package maaext

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	maa "github.com/MaaXYZ/maa-framework-go/v4"

	"github.com/portwatcher/aliceloop/pkg/bridge/sim"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// The shape Maa v5.14.3 gives an Or's DetailJson: one entry per branch it
// ran, a missed branch with a null box (the Genshin probe frames of
// 2026-11-28 show the same for And).
const (
	missedCrop = `{"algorithm":"OCR","box":null,"detail":{"all":[{"box":[1060,24,60,34],"score":0.23,"text":"o"}],"best":null,"filtered":[]},"name":"Read.CraftCondensedA","reco_id":1}`
	hitCrop    = `{"algorithm":"OCR","box":[1086,32,12,18],"detail":{"all":[{"box":[1086,32,12,18],"score":0.98,"text":"0"}],"best":{"box":[1086,32,12,18],"score":0.98,"text":"0"},"filtered":[{"box":[1086,32,12,18],"score":0.98,"text":"0"}]},"name":"Read.CraftCondensedB","reco_id":2}`
	otherCrop  = `{"algorithm":"OCR","box":[1100,30,10,18],"detail":{"filtered":[{"box":[1100,30,10,18],"score":0.9,"text":"8"}]},"name":"Read.Other","reco_id":3}`
	template   = `{"algorithm":"TemplateMatch","box":[5,6,7,8],"detail":{"filtered":[{"box":[5,6,7,8],"score":0.9}]},"name":"Icon","reco_id":4}`
)

func TestOrReadingIsItsFirstBranchThatHit(t *testing.T) {
	text := func(boxes []node.Box) string {
		return node.Observation{Hit: true, Boxes: boxes}.Value(node.KindText)
	}
	cases := []struct {
		name, detail, want string
		ok                 bool
	}{
		{"fallback crop", "[" + missedCrop + "," + hitCrop + "]", "0", true},
		{"first crop wins", "[" + hitCrop + "," + otherCrop + "]", "0", true},
		{"nested or", `[` + missedCrop + `,{"algorithm":"Or","box":[1086,32,12,18],"detail":[` + missedCrop + `,` + hitCrop + `],"name":"Inner","reco_id":5}]`, "0", true},
		{"no text branch", "[" + missedCrop + "," + template + "]", "", true},
		{"nothing hit", "[" + missedCrop + "]", "", false},
		{"not json", "{}", "", false},
	}
	for _, c := range cases {
		boxes, ok := orBranchBoxes(c.detail)
		if ok != c.ok || text(boxes) != c.want {
			t.Errorf("%s: boxes %+v ok %v, want text %q ok %v", c.name, boxes, ok, c.want, c.ok)
		}
	}
	// Through observation: an Or hit reads as its branch, with the branch's
	// box; an And keeps its combined box and no text.
	or := &maa.RecognitionDetail{Algorithm: string(maa.RecognitionTypeOr), Hit: true, Box: maa.Rect{1086, 32, 12, 18},
		DetailJson: "[" + missedCrop + "," + hitCrop + "]"}
	obs := observation(or)
	if got := obs.Value(node.KindNumber); got != "0" || len(obs.Boxes) != 1 || obs.Boxes[0].X != 1086 {
		t.Fatalf("or observation %+v value %q", obs, got)
	}
	and := &maa.RecognitionDetail{Algorithm: string(maa.RecognitionTypeAnd), Hit: true, Box: maa.Rect{1, 2, 3, 4},
		DetailJson: "[" + hitCrop + "," + otherCrop + "]"}
	if obs := observation(and); obs.Value(node.KindText) != "" || len(obs.Boxes) != 1 || obs.Boxes[0].X != 1 {
		t.Fatalf("and observation %+v", obs)
	}
	// A missed Or reads nothing, as any missed node.
	if obs := observation(&maa.RecognitionDetail{Algorithm: string(maa.RecognitionTypeOr), DetailJson: "[" + missedCrop + "]"}); obs.Hit || obs.Value(node.KindText) != "" {
		t.Fatalf("missed or %+v", obs)
	}
}

// TestOrReadingFallsBackThroughMaa reads an Or of two OCR crops of the
// simulator's main page through Maa: the first crop holds no text, the
// second the page's label, and the reading is the label with its own box.
func TestOrReadingFallsBackThroughMaa(t *testing.T) {
	// A workbench keeps Maa's log open past the test, as a cook's does.
	rt := testRuntime(t, IdleLogDir())
	menu := sim.GenshinMenu()
	menu.Face = cjkFace(t, 20)
	b := recipe.MenuChain()
	label := func(roi *[4]int) recipe.Recognition {
		return recipe.Recognition{Type: recipe.OCR, ROI: roi, OCR: &recipe.OCRParams{Expected: []string{"^派蒙菜单$"}}}
	}
	idle := recipe.Action{Type: recipe.DoNothing}
	b.Nodes = append(b.Nodes,
		recipe.Node{Name: "Read.Corner", Recognition: label(&[4]int{0, 0, 40, 40}), Action: idle},
		recipe.Node{Name: "Read.Label", Recognition: label(nil), Action: idle},
		recipe.Node{Name: "Read.Either", Recognition: recipe.Recognition{Type: recipe.Or, AnyOf: []string{"Read.Corner", "Read.Label"}}, Action: idle})
	dir := filepath.Join(t.TempDir(), "recipe")
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := recipe.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	w, err := OpenWorkbench(WorkbenchOptions{Runtime: rt, Custom: &DriverController{Driver: menu, Ctx: ctx}})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Load(dir, loaded.Catalog(), loaded, nil); err != nil {
		t.Fatal(err)
	}
	img, err := w.Capture()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]node.Observation{}
	err = w.probe(func(mctx *maa.Context) error {
		for _, name := range []string{"Read.Corner", "Read.Label", "Read.Either"} {
			obs, err := frameObserver{mctx, img}.Observe(name)
			if err != nil {
				return err
			}
			got[name] = obs
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	page, either := got["Read.Label"], got["Read.Either"]
	if got["Read.Corner"].Hit || !page.Hit || len(page.Boxes) != 1 {
		t.Fatalf("crops: corner %+v page %+v", got["Read.Corner"], page)
	}
	if either.Value(node.KindText) != "派蒙菜单" || len(either.Boxes) != 1 || either.Boxes[0] != page.Boxes[0] {
		t.Fatalf("or reading %+v, want the page crop's %+v", either, page.Boxes)
	}
}
