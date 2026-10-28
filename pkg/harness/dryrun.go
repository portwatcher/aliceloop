package harness

import (
	"encoding/json"

	"github.com/portwatcher/aliceloop/pkg/cond"
	"github.com/portwatcher/aliceloop/pkg/node"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

// MenuChainScript is the scripted model of `aliceloop build --dry-run`: it
// builds the simulator's menu chain 角色 → 圣遗物 → 圣遗物推荐 → 来源 →
// 传送 (pkg/bridge/sim GenshinMenu) the way a model would, one verified step
// at a time, and ends verified. Image ids are deterministic: every
// screenshot, input after-frame and pre-run frame takes the next one.
func MenuChainScript() []ScriptStep {
	game := recipe.Game{ID: "simulator", Title: "simulator (Genshin Impact menu tree)", WindowTitle: "sim", Language: "zh-CN", Platform: recipe.PlatformWindows}
	started := game
	started.StartScreen = "main"
	click := func(x, y int, label string) ScriptStep {
		return ScriptStep{Calls: []ScriptCall{{"click", ClickArgs{X: x, Y: y, ExpectText: &label}}}}
	}
	ocr := func(img string) ScriptStep {
		return ScriptStep{Calls: []ScriptCall{{"ocr", OCRArgs{Image: img, Expected: []string{}}}}}
	}
	test := func(img string, nodes ...string) ScriptCall {
		return ScriptCall{"test_node", TestNodeArgs{Image: img, Nodes: nodes}}
	}
	return []ScriptStep{
		{Text: "Writing the game block first so the executable can be stored per game.", Calls: []ScriptCall{patch(
			set("game", game), putNode(recipe.Node{Name: "Start", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.DoNothing}}), set("entry", "Start"))}},
		{Calls: []ScriptCall{
			{"ask_exe_dir", AskExeArgs{Question: "Where is the simulator's executable?"}},
			{"launch_game", LaunchArgs{}},
			{"find_window", FindWindowArgs{TimeoutS: 10}},
		}},
		{Calls: []ScriptCall{{"screenshot", Empty{}}}},
		ocr("img-0001"),
		{Text: "The main menu reads 派蒙菜单; 补充树脂 is a purchase and goes into avoid.", Calls: []ScriptCall{patch(
			putNode(signature("Sig.Main", "^派蒙菜单$")), putScreen("main", "Sig.Main"),
			set("game", started), set("avoid", []string{"补充树脂"}), set("client_size", []int{640, 360}))}},
		{Calls: []ScriptCall{{"screenshot", Empty{}}, test("img-0002", "Sig.Main")}},
		click(66, 96, "角色"),
		ocr("img-0003"),
		click(46, 176, "圣遗物"),
		ocr("img-0004"),
		click(306, 306, "圣遗物推荐"),
		ocr("img-0005"),
		click(206, 306, "来源"),
		ocr("img-0006"),
		{Text: "Writing the chain; the teleport is an AliceRequire guarded on the source page's own text and never clicked while exploring.", Calls: []ScriptCall{chainPatch()}},
		{Calls: []ScriptCall{
			test("img-0002", "Sig.Main", "Tap.Character"),
			test("img-0003", "Sig.Character", "Tap.Artifacts"),
			test("img-0004", "Sig.Artifacts", "Tap.Recommend"),
			test("img-0005", "Sig.Recommend", "Tap.Source"),
			test("img-0006", "Sig.Source", "Read.Page", "Find.Teleport", "Teleport"),
		}},
		click(586, 26, "关闭"),
		click(586, 26, "返回"),
		click(586, 26, "返回"),
		click(586, 26, "返回"),
		{Calls: []ScriptCall{{"run_entry", RunEntryArgs{Entry: "Start", TimeoutS: 120, StopOnBlocker: true}}}},
		{Calls: []ScriptCall{{"finish", FinishArgs{Summary: "The menu chain passed live from the main menu."}}}},
	}
}

func patch(ops ...PatchOp) ScriptCall {
	return ScriptCall{"recipe_patch", PatchArgs{Ops: ops, Assumptions: []NewAssumption{}, VerifyAssumptions: []VerifyArg{}}}
}

func jsonText(v any) *string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	s := string(b)
	return &s
}

func set(field string, v any) PatchOp {
	return PatchOp{Op: opSet, Name: &field, Value: jsonText(v)}
}

func putNode(n recipe.Node) PatchOp { return PatchOp{Op: opPutNode, Value: jsonText(n)} }

func putScreen(name, sig string) PatchOp {
	return PatchOp{Op: opPutScreen, Value: jsonText(node.ScreenDef{Name: name, Signature: sig})}
}

func signature(name, expected string) recipe.Node {
	return recipe.Node{Name: name, Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{expected}}}, Action: recipe.Action{Type: recipe.DoNothing}}
}

func ms(v int) *int { return &v }

// chainPatch is the menu chain: one shared next list, later steps first.
func chainPatch() ScriptCall {
	fast := func(n recipe.Node) recipe.Node {
		n.TimeoutMS, n.RateLimitMS, n.PreDelayMS, n.PostDelayMS = ms(5000), ms(100), ms(0), ms(300)
		return n
	}
	chain := []recipe.Ref{{Node: "Done"}, {Node: "Teleport"}, {Node: "Tap.Source"}, {Node: "Tap.Recommend"}, {Node: "Tap.Artifacts"}, {Node: "Tap.Character"}}
	blocked := []recipe.Ref{{Node: "Blocked"}}
	tap := func(name, label string) recipe.Node {
		return fast(recipe.Node{Name: name, Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{Expected: []string{"^" + label + "$"}}},
			Action: recipe.Action{Type: recipe.Click}, Next: chain, OnError: blocked, MaxHit: ms(3)})
	}
	teleport := fast(recipe.Node{Name: "Teleport", Recognition: recipe.Recognition{Type: node.Screen, Screen: &node.ScreenParams{Expect: []string{"source"}}},
		Action: recipe.Action{Type: node.Require, Require: &node.RequireParams{
			Readings: []node.Reading{{Name: "page", Node: "Read.Page", Kind: node.KindText}, {Name: "teleport", Node: "Find.Teleport", Kind: node.KindText}},
			When:     cond.Condition{All: []cond.Condition{{ROI: "page", Contains: "罪祸的终末"}, {ROI: "teleport", Equals: "传送"}}},
			Click:    "teleport"}},
		Next: chain, OnError: blocked})
	ops := []PatchOp{
		putNode(signature("Sig.Character", "^桑多涅$")), putNode(signature("Sig.Artifacts", "^生之花$")),
		putNode(signature("Sig.Recommend", "昔时之歌")), putNode(signature("Sig.Source", "罪祸的终末")),
		putNode(signature("Sig.Teleported", "^秘境门前$")),
		putNode(recipe.Node{Name: "Read.Page", Recognition: recipe.Recognition{Type: recipe.OCR, OCR: &recipe.OCRParams{}}, Action: recipe.Action{Type: recipe.DoNothing}}),
		putNode(signature("Find.Teleport", "^传送$")),
		putNode(recipe.Node{Name: "Done", Recognition: recipe.Recognition{Type: node.Screen, Screen: &node.ScreenParams{Expect: []string{"teleported"}}}, Action: recipe.Action{Type: recipe.DoNothing}}),
		putNode(teleport),
		putNode(tap("Tap.Source", "来源")), putNode(tap("Tap.Recommend", "圣遗物推荐")),
		putNode(tap("Tap.Artifacts", "圣遗物")), putNode(tap("Tap.Character", "角色")),
		putNode(fast(recipe.Node{Name: "Blocked", Recognition: recipe.Recognition{Type: recipe.DirectHit},
			Action: recipe.Action{Type: node.Resolve, Resolve: &node.ResolveParams{Kind: "unknown_screen", Reason: "no menu step matched"}}, Next: chain})),
		putNode(fast(recipe.Node{Name: "Start", Recognition: recipe.Recognition{Type: recipe.DirectHit}, Action: recipe.Action{Type: recipe.DoNothing}, Next: chain, OnError: blocked})),
		putScreen("character", "Sig.Character"), putScreen("artifacts", "Sig.Artifacts"), putScreen("recommend", "Sig.Recommend"),
		putScreen("source", "Sig.Source"), putScreen("teleported", "Sig.Teleported"),
		set("entries", []recipe.Entry{{Name: "Start", Description: "Open the domain's source page from the main menu and teleport there.", Timeout: "2m"}}),
	}
	return patch(ops...)
}
