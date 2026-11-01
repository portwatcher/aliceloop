package recipe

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
	if strings.Join(start.Next, ",") != "Wait.Loading,Popup.Dismiss,Done,Teleport,Tap.Source,Tap.Recommend,Tap.Artifacts,Decide.Main" || start.OnError[0] != "Blocked" || start.Timeout != 5000 {
		t.Fatalf("start: %+v", start)
	}
	teleport := p["Teleport"]
	if teleport.Recognition.Type != "Custom" || teleport.Recognition.Param["custom_recognition"] != node.Screen ||
		teleport.Action.Type != "Custom" || teleport.Action.Param["custom_action"] != node.Require {
		t.Fatalf("teleport: %+v", teleport)
	}
	guard := teleport.Action.Param["custom_action_param"].(map[string]any)
	if avoid := guard["avoid"].([]any); len(avoid) != 2 || avoid[0] != "补充树脂" || avoid[1] != "确认" {
		t.Fatalf("recipe avoid labels were not merged into the guard: %v", guard)
	}
	if got := p["Tap.Recommend"].Recognition.Param["expected"].([]any); got[0] != "^圣遗物推荐$" {
		t.Fatalf("expected: %v", got)
	}
	if p["Sig.Purchase"].Recognition.Type != "And" {
		t.Fatalf("purchase signature: %+v", p["Sig.Purchase"])
	}
}

// The dismiss node is authorized by the dialog's own labels: on a frame that
// only shows a 关闭, as the source page does, it sends nothing. 确认 is an
// avoid label, so no recipe node can be written to tap it.
func TestMenuChainDismissesOnlyTheDialogAndNeverConfirms(t *testing.T) {
	b := MenuChain()
	var dismiss *node.RequireParams
	for _, n := range b.Nodes {
		if n.Name == "Popup.Dismiss" {
			dismiss = n.Action.Require
		}
	}
	if dismiss == nil {
		t.Fatal("no Popup.Dismiss")
	}
	labels := func(texts map[string]string) node.Observed {
		o := node.Observed{Values: map[string]string{}, Observations: map[string]node.Observation{}}
		for name, text := range texts {
			obs := node.Observation{Hit: true, Boxes: []node.Box{{X: 200, Y: 230, W: 40, H: 20, Text: text}}}
			if name == "confirm" {
				obs.Boxes[0].X = 380
			}
			o.Values[name], o.Observations[name] = text, obs
		}
		return o
	}
	in, err := dismiss.Authorize(labels(map[string]string{"notice": "提示", "confirm": "确认", "close": "关闭"}))
	if err != nil || in.Click == nil || in.Click.Text != "关闭" {
		t.Fatalf("dialog: %+v, %v", in, err)
	}
	if _, err := dismiss.Authorize(labels(map[string]string{"close": "关闭"})); err == nil {
		t.Fatal("a 关闭 without the dialog was authorized")
	}
	b.Nodes = append(b.Nodes, Node{Name: "Tap.Confirm", Recognition: Recognition{Type: OCR, OCR: &OCRParams{Expected: []string{"^确认$"}}}, Action: Action{Type: Click}})
	if err := b.Validate(); err == nil || !strings.Contains(err.Error(), "确认") {
		t.Fatalf("a Click on 确认 validated: %v", err)
	}
}

func TestValidationRefusesUnsafeOrDanglingData(t *testing.T) {
	cases := map[string]func(*Recipe){
		"click on avoided label": func(b *Recipe) {
			b.Nodes = append(b.Nodes, Node{Name: "Buy", Recognition: Recognition{Type: OCR, OCR: &OCRParams{Expected: []string{"树脂"}}}, Action: Action{Type: Click}})
		},
		"click on any text": func(b *Recipe) {
			b.Nodes = append(b.Nodes, Node{Name: "Any", Recognition: Recognition{Type: OCR, OCR: &OCRParams{}}, Action: Action{Type: Click}})
		},
		"command action": func(b *Recipe) { b.Nodes[0].Action = Action{Type: "Command"} },
		"dangling next":  func(b *Recipe) { b.Nodes[0].Next = append(b.Nodes[0].Next, Ref{Node: "Nowhere"}) },
		"two blocks":     func(b *Recipe) { b.Nodes[0].Recognition.OCR = &OCRParams{} },
		"unknown screen": func(b *Recipe) { b.Nodes[1].Recognition.Screen = &node.ScreenParams{Expect: []string{"inventory"}} },
		"recorded input": func(b *Recipe) {
			b.Attachments = []Attachment{{ID: "tape", Kind: "recording", Path: "tape.jsonl", SHA256: strings.Repeat("0", 64)}}
		},
		"undefined entry": func(b *Recipe) { b.Entry = "Missing" },
		"one-sided frame": func(b *Recipe) { b.ClientSize = []int{1600} },
		"tiny frame":      func(b *Recipe) { b.ClientSize = []int{160, 90} },
		"negative guard": func(b *Recipe) {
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

func TestRoutesNameADeclaredMapFrame(t *testing.T) {
	dir := t.TempDir()
	write := func(path string, v any) Attachment {
		var data []byte
		if b, ok := v.([]byte); ok {
			data = b
		} else {
			data, _ = json.Marshal(v)
		}
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return Attachment{Path: path, SHA256: Hash(data)}
	}
	img := write("map/teyvat.png", []byte("png bytes"))
	img.ID, img.Kind = "teyvat_map", KindWorldMap
	frame := write("map/teyvat.json", node.MapFrame{ID: "teyvat", Image: "teyvat_map", Units: "game", OriginX: 10, OriginY: 20, Scale: 1, YAxis: "down"})
	frame.ID, frame.Kind = "teyvat", KindMapFrame
	route := write("routes/r.json", node.Route{ID: "r", Frame: "teyvat", Waypoints: []node.RouteWaypoint{{ID: "a", X: 1, Y: 2}}})
	route.ID, route.Kind = "r", KindRoute
	b := MenuChain()
	b.Attachments = []Attachment{img, frame, route}
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if f, err := l.MapFrame("teyvat"); err != nil || f.OriginY != 20 {
		t.Fatalf("frame: %+v %v", f, err)
	}
	bad := write("routes/r.json", node.Route{ID: "r", Frame: "teyvat_map", Waypoints: []node.RouteWaypoint{{ID: "a"}}})
	bad.ID, bad.Kind = "r", KindRoute
	b.Attachments = []Attachment{img, frame, bad}
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "not a map_frame") {
		t.Fatalf("route on an image accepted: %v", err)
	}
}

// A declared frame survives write and load; a recipe without one has none.
func TestFrameRoundTrips(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "menu_chain")
	b := MenuChain()
	b.ClientSize = []int{1600, 900}
	if err := b.Write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.ClientSize) != 2 || l.ClientSize[0] != 1600 || l.ClientSize[1] != 900 {
		t.Fatalf("frame %v", l.ClientSize)
	}
	if len(MenuChain().ClientSize) != 0 {
		t.Fatal("the menu chain declares a client size")
	}
}
