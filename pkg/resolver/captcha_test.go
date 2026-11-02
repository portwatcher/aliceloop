package resolver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/operator"
)

// A failed answer must leave enough room to clear the field, read the new
// challenge and submit again. Neither a known background nor a tiny overlay
// disappearing necessarily changes Pause's coarse screen classification.
func TestComputerRetriesCaptchaAndVerifiesFreshCompletion(t *testing.T) {
	d := &desk{stage: stage{screen: "login"}}
	actions := []operator.Action{{Kind: operator.Click, X: 50, Y: 50}, {Kind: operator.Type, Text: "aB39"}, {Kind: operator.Key, Key: "ENTER"}}
	for range 6 {
		actions = append(actions, operator.Action{Kind: operator.Key, Key: "BACKSPACE"})
	}
	actions = append(actions, operator.Action{Kind: operator.Type, Text: "Z7c2"}, operator.Action{Kind: operator.Key, Key: "ENTER"}, operator.Action{Kind: operator.Done}, operator.Action{Kind: operator.Done})
	op := &script{actions: actions}
	b := blockerOn(d)
	b.Kind = "captcha"
	out, detail, err := (Computer{Operator: op, Settle: 1}).Resolve(context.Background(), b)
	if err != nil || out != Resolved || len(op.turns) != len(actions) {
		t.Fatalf("%v %q %v; turns %d", out, detail, err, len(op.turns))
	}
	if !strings.Contains(strings.Join(d.inputs, "|"), "type aB39|key ENTER") || !strings.Contains(strings.Join(d.inputs, "|"), "type Z7c2|key ENTER") {
		t.Fatalf("answers were not entered exactly: %v", d.inputs)
	}
	if !strings.Contains(op.turns[len(op.turns)-1].State, `"verifying_completion":true`) {
		t.Fatal("done was not confirmed on a fresh observation")
	}
	if first := op.turns[0]; first.Width != 2048 || first.Height != 1152 {
		t.Fatalf("captcha was downsampled: %dx%d", first.Width, first.Height)
	}
}

func TestComputerDoesNotTreatAChangedChallengeAsSuccess(t *testing.T) {
	d := &desk{stage: stage{screen: "unknown", changed: true}}
	op := &script{actions: []operator.Action{{Kind: operator.Done}, {Kind: operator.GiveUp}}}
	b := blockerOn(d)
	out, detail, err := (Computer{Operator: op, Settle: 1}).Resolve(context.Background(), b)
	if err != nil || out != NotMine || len(op.turns) != 2 {
		t.Fatalf("a changed frame alone resolved: %v %q %v; turns %d", out, detail, err, len(op.turns))
	}
}

func (d *desk) Drag(_ context.Context, x, y, x2, y2, ms int) error {
	return d.note(fmtDrag(x, y, x2, y2, ms))
}

func fmtDrag(x, y, x2, y2, ms int) string {
	return fmt.Sprintf("drag %d,%d to %d,%d for %d", x, y, x2, y2, ms)
}

func TestComputerZoomMapsDragBackToTheScreen(t *testing.T) {
	var actions []operator.Action
	if err := json.Unmarshal([]byte(`[{"action":"zoom","x":100,"y":50,"width":200,"height":100},{"action":"drag","x":20,"y":10,"x2":150,"y2":40,"duration_ms":650},{"action":"give_up"}]`), &actions); err != nil {
		t.Fatal(err)
	}
	d := &desk{stage: stage{screen: "unknown"}}
	op := &script{actions: actions}
	b := blockerOn(d)
	b.Frame = wide(color.Gray{40})
	out, detail, err := (Computer{Operator: op, Settle: 1, MaxWidth: 1024}).Resolve(context.Background(), b)
	if err != nil || out != NotMine || len(op.turns) != 3 {
		t.Fatalf("%v %q %v; turns %d", out, detail, err, len(op.turns))
	}
	if got := strings.Join(d.inputs, "|"); got != "drag 220,110 to 350,140 for 650" {
		t.Fatalf("crop coordinates: %s", got)
	}
	img, err := png.Decode(bytes.NewReader(op.turns[1].Frame))
	if err != nil || img.Bounds() != image.Rect(0, 0, 400, 200) {
		t.Fatalf("native crop: %v %v", img, err)
	}
	if op.turns[2].Width != 1024 {
		t.Fatal("input did not restore the full overview")
	}
}
