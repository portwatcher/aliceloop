package bundle

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/node"
)

func TestMenuChainBecomesAMaaPipeline(t *testing.T) {
	b := MenuChain()
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := b.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]struct {
		Recognition struct {
			Type  string         `json:"type"`
			Param map[string]any `json:"param"`
		} `json:"recognition"`
		Action struct {
			Type  string         `json:"type"`
			Param map[string]any `json:"param"`
		} `json:"action"`
		Next    []string `json:"next"`
		OnError []string `json:"on_error"`
		Timeout int      `json:"timeout"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	start := p["Start"]
	if strings.Join(start.Next, ",") != "Done,Teleport,Tap.Source,Tap.Recommend,Tap.Artifacts,Decide.Main" || start.OnError[0] != "Blocked" || start.Timeout != 5000 {
		t.Fatalf("start: %+v", start)
	}
	teleport := p["Teleport"]
	if teleport.Recognition.Type != "Custom" || teleport.Recognition.Param["custom_recognition"] != node.Screen ||
		teleport.Action.Type != "Custom" || teleport.Action.Param["custom_action"] != node.Require {
		t.Fatalf("teleport: %+v", teleport)
	}
	guard := teleport.Action.Param["custom_action_param"].(map[string]any)
	if avoid := guard["avoid"].([]any); len(avoid) != 1 || avoid[0] != "补充树脂" {
		t.Fatalf("bundle avoid labels were not merged into the guard: %v", guard)
	}
	if got := p["Tap.Recommend"].Recognition.Param["expected"].([]any); got[0] != "^圣遗物推荐$" {
		t.Fatalf("expected: %v", got)
	}
	if p["Sig.Purchase"].Recognition.Type != "And" {
		t.Fatalf("purchase signature: %+v", p["Sig.Purchase"])
	}
}

func TestValidationRefusesUnsafeOrDanglingData(t *testing.T) {
	cases := map[string]func(*Bundle){
		"click on avoided label": func(b *Bundle) {
			b.Nodes = append(b.Nodes, Node{Name: "Buy", Recognition: Recognition{Type: OCR, OCR: &OCRParams{Expected: []string{"树脂"}}}, Action: Action{Type: Click}})
		},
		"click on any text": func(b *Bundle) {
			b.Nodes = append(b.Nodes, Node{Name: "Any", Recognition: Recognition{Type: OCR, OCR: &OCRParams{}}, Action: Action{Type: Click}})
		},
		"command action": func(b *Bundle) { b.Nodes[0].Action = Action{Type: "Command"} },
		"dangling next":  func(b *Bundle) { b.Nodes[0].Next = append(b.Nodes[0].Next, Ref{Node: "Nowhere"}) },
		"two blocks":     func(b *Bundle) { b.Nodes[0].Recognition.OCR = &OCRParams{} },
		"unknown screen": func(b *Bundle) { b.Nodes[1].Recognition.Screen = &node.ScreenParams{Expect: []string{"inventory"}} },
		"recorded input": func(b *Bundle) {
			b.Attachments = []Attachment{{ID: "tape", Kind: "recording", Path: "tape.jsonl", SHA256: strings.Repeat("0", 64)}}
		},
		"undefined entry": func(b *Bundle) { b.Entry = "Missing" },
		"negative guard": func(b *Bundle) {
			b.Nodes[2].Action.Require.When = b.Nodes[2].Action.Require.When.All[0]
			b.Nodes[2].Action.Require.When.Contains, b.Nodes[2].Action.Require.When.NotContains = "", "补充树脂"
		},
	}
	for name, mutate := range cases {
		b := MenuChain()
		mutate(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestWriteLoadPinsAttachmentsAndThePipeline(t *testing.T) {
	dir := t.TempDir()
	route := node.Route{ID: "patrol", Waypoints: []node.RouteWaypoint{{ID: "a", X: 1, Y: 2}}}
	data, _ := json.Marshal(route)
	if err := os.MkdirAll(filepath.Join(dir, "routes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "routes", "patrol.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	b := MenuChain()
	b.Attachments = []Attachment{{ID: "patrol", Kind: KindRoute, Path: "routes/patrol.json", SHA256: Hash(data)}}
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := l.Route("patrol"); err != nil || r.Waypoints[0].Y != 2 {
		t.Fatalf("route: %+v %v", r, err)
	}
	pipeline := filepath.Join(dir, "pipeline", "menu_chain.json")
	raw, _ := os.ReadFile(pipeline)
	if err := os.WriteFile(pipeline, []byte(strings.Replace(string(raw), "^传送$", "传送", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "edited by hand") {
		t.Fatalf("hand-edited pipeline: %v", err)
	}
	if err := os.WriteFile(pipeline, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "routes", "patrol.json"), []byte(`{"id":"patrol","waypoints":[{"id":"a","x":9,"y":9}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed attachment: %v", err)
	}
}
