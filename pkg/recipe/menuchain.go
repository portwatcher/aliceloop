package recipe

import (
	"github.com/portwatcher/aliceloop/pkg/cond"
	"github.com/portwatcher/aliceloop/pkg/node"
)

// MenuChain is the simulator's Genshin menu chain 角色 → 圣遗物 → 圣遗物推荐
// → 来源 → 传送 as a recipe.
//
// The steps share one ordered
// next list: a page that shows a later step matches that step first, so the
// page header 圣遗物 loses to the button 圣遗物推荐. The labels are anchored
// OCR expectations; the resin purchase 补充树脂 is an avoid label that no
// Click may match. The irreversible teleport is an AliceRequire guarded on
// the source page's own text, authorized and located on one fresh frame.
// On the main page AliceDecide chooses between two eligible entries; with a
// single eligible candidate no decider is called, and the bag, which leads
// nowhere useful, is never taken alone.
//
// A dialog over a page needs no model: Popup.Dismiss comes early in the shared
// next list and closes it, authorized on the dialog's own three labels so the
// 关闭 of the source page never matches. 确认 is an avoid label: it takes part
// in the signature and no input may target it.
func MenuChain() Recipe {
	fast := func(n Node) Node {
		n.TimeoutMS, n.RateLimitMS, n.PreDelayMS, n.PostDelayMS = ms(5000), ms(100), ms(0), ms(150)
		return n
	}
	ocr := func(expected ...string) Recognition {
		return Recognition{Type: OCR, OCR: &OCRParams{Expected: expected}}
	}
	chain := []Ref{{Node: "Wait.Loading"}, {Node: "Popup.Dismiss"}, {Node: "Done"}, {Node: "Teleport"}, {Node: "Tap.Source"}, {Node: "Tap.Recommend"}, {Node: "Tap.Artifacts"}, {Node: "Decide.Main"}}
	blocked := []Ref{{Node: "Blocked"}}
	popup := Recognition{Type: And, AllOf: []string{"Lbl.Notice", "Lbl.Confirm", "Find.Close"}}
	// max_hit bounds a label that keeps matching without progress, such as
	// a page header equal to the button that opened it: after three hits the
	// node is skipped, the next list times out and on_error runs.
	tap := func(name, label string) Node {
		return fast(Node{Name: name, Recognition: ocr("^" + label + "$"), Action: Action{Type: Click}, Next: chain, OnError: blocked, MaxHit: ms(3)})
	}
	signature := func(name string, r Recognition) Node {
		return Node{Name: name, Recognition: r, Action: Action{Type: DoNothing}}
	}
	return Recipe{
		Version: Version, Name: "menu_chain", Game: Game{ID: "simulator", Title: "simulator (Genshin Impact menu tree)", WindowTitle: "sim", Language: "zh-CN", Platform: PlatformWindows, StartScreen: "main"}, Entry: "Start",
		Avoid: []string{"补充树脂", "确认"},
		Screens: []node.ScreenDef{
			{Name: "main", Signature: "Sig.Main"}, {Name: "character", Signature: "Sig.Character"},
			{Name: "artifacts", Signature: "Sig.Artifacts"}, {Name: "recommend", Signature: "Sig.Recommend"},
			{Name: "source", Signature: "Sig.Source"}, {Name: "teleported", Signature: "Sig.Teleported"},
			{Name: "purchase", Signature: "Sig.Purchase"}, {Name: "popup", Signature: "Sig.Popup"},
		},
		Nodes: []Node{
			fast(Node{Name: "Start", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: DoNothing}, Next: chain, OnError: blocked}),
			{Name: "Done", Recognition: Recognition{Type: node.Screen, Screen: &node.ScreenParams{Expect: []string{"teleported"}}}, Action: Action{Type: DoNothing}},
			fast(Node{Name: "Teleport", Recognition: Recognition{Type: node.Screen, Screen: &node.ScreenParams{Expect: []string{"source"}}},
				Action: Action{Type: node.Require, Require: &node.RequireParams{
					Readings: []node.Reading{{Name: "page", Node: "Read.Page", Kind: node.KindText}, {Name: "teleport", Node: "Find.Teleport", Kind: node.KindText}},
					When:     cond.Condition{All: []cond.Condition{{ROI: "page", Contains: "罪祸的终末"}, {ROI: "teleport", Equals: "传送"}}},
					Click:    "teleport"}},
				Next: chain, OnError: blocked}),
			tap("Tap.Source", "来源"),
			tap("Tap.Recommend", "圣遗物推荐"),
			tap("Tap.Artifacts", "圣遗物"),
			tap("Tap.Character", "角色"),
			tap("Tap.Bag", "背包"),
			fast(Node{Name: "Decide.Main", Recognition: Recognition{Type: node.Decide, Decide: &node.DecideParams{
				Rules: "Open the character screen; the bag does not lead to artifact sources.",
				Candidates: []node.Candidate{
					{Node: "Tap.Character", Description: "Open 角色 (characters)"},
					{Node: "Tap.Bag", Description: "Open 背包 (bag)", Alternative: true},
				}}}, Action: Action{Type: DoNothing}}),
			fast(Node{Name: "Blocked", Recognition: Recognition{Type: DirectHit}, Action: Action{Type: node.Resolve, Resolve: &node.ResolveParams{Kind: "unknown_screen", Reason: "no menu step matched"}}, Next: chain}),
			// A loading frame is a known transient state. Recognize its small
			// label before scanning the menu and capture again without input.
			// Slow OCR must not spend the entire next-list timeout on one frame.
			fast(Node{Name: "Wait.Loading", Recognition: Recognition{Type: OCR, ROI: &[4]int{260, 280, 140, 70}, OCR: &OCRParams{Expected: []string{"^加载中$"}, OnlyRec: true}},
				Action: Action{Type: DoNothing}, Next: chain, OnError: blocked, MaxHit: ms(30)}),
			// max_hit bounds a dialog that does not close; the next list then
			// times out and on_error raises the blocker.
			fast(Node{Name: "Popup.Dismiss", Recognition: popup,
				Action: Action{Type: node.Require, Require: &node.RequireParams{
					Readings: []node.Reading{{Name: "notice", Node: "Lbl.Notice", Kind: node.KindText}, {Name: "confirm", Node: "Lbl.Confirm", Kind: node.KindText}, {Name: "close", Node: "Find.Close", Kind: node.KindText}},
					When:     cond.Condition{All: []cond.Condition{{ROI: "notice", Equals: "提示"}, {ROI: "confirm", Equals: "确认"}, {ROI: "close", Equals: "关闭"}}},
					Click:    "close"}},
				Next: chain, OnError: blocked, MaxHit: ms(10)}),
			signature("Read.Page", Recognition{Type: OCR, OCR: &OCRParams{}}),
			signature("Find.Teleport", ocr("^传送$")),
			signature("Sig.Main", ocr("^派蒙菜单$")),
			signature("Sig.Character", ocr("^桑多涅$")),
			signature("Sig.Artifacts", ocr("^生之花$")),
			signature("Sig.Recommend", ocr("昔时之歌")),
			signature("Sig.Source", ocr("罪祸的终末")),
			signature("Sig.Teleported", ocr("^秘境门前$")),
			signature("Lbl.Resin", ocr("^补充树脂$")),
			signature("Lbl.Confirm", ocr("^确认$")),
			signature("Sig.Purchase", Recognition{Type: And, AllOf: []string{"Lbl.Resin", "Lbl.Confirm"}}),
			// The small roi comes first in the And: most frames have no dialog
			// and should not pay for full-screen OCR to say so.
			signature("Lbl.Notice", Recognition{Type: OCR, ROI: &[4]int{270, 70, 140, 70}, OCR: &OCRParams{Expected: []string{"^提示$"}, OnlyRec: true}}),
			signature("Find.Close", ocr("^关闭$")),
			signature("Sig.Popup", popup),
		},
	}
}

func ms(v int) *int { return &v }
