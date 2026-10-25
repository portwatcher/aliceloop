package recipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExamplesAndRoundTrip(t *testing.T) {
	for _, name := range []string{"aion2_gathering", "gacha_daily", "zzz_daily_battery", "zzz_daily"} {
		t.Run(name, func(t *testing.T) {
			r, e := Load(filepath.Join("../../examples", name+".alice.yaml"))
			if e != nil {
				t.Fatal(e)
			}
			file := filepath.Join(t.TempDir(), "roundtrip.yaml")
			if e = Save(file, r); e != nil {
				t.Fatal(e)
			}
			again, e := Load(file)
			if e != nil || again.Name != r.Name || len(again.Choices) != len(r.Choices) {
				t.Fatalf("recipe did not round trip: %v", e)
			}
		})
	}
}
func TestRejectMalformedRecipes(t *testing.T) {
	b, e := os.ReadFile("../../examples/gacha_daily.alice.yaml")
	if e != nil {
		t.Fatal(e)
	}
	base := string(b)
	cases := map[string]string{
		"unknown field":      base + "\nunknown_field: true\n",
		"unsupported action": strings.Replace(base, "action: tap", "action: execute_shell", 1),
		"empty tap_text":     strings.Replace(base, "action: tap, x: 1750, y: 120", "action: tap_text, text: \"\"", 1),
		"invalid adb_config": strings.Replace(base, "adb_serial: \"127.0.0.1:5555\"", "adb_serial: \"127.0.0.1:5555\"\n  adb_config: \"not-json\"", 1),
		"unknown task":       strings.Replace(base, "tasks: [open_daily,", "tasks: [missing,", 1),
		"multiple documents": base + "\n---\nname: other\n",
		"negative duration":  strings.Replace(base, "duration_ms: 1000", "duration_ms: -1", 1),
		"duplicate choice":   strings.Replace(base, "id: collect_daily", "id: open_daily", 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, e := Parse([]byte(body)); e == nil {
				t.Fatal("invalid recipe accepted")
			}
		})
	}
	valid := strings.Replace(base, "adb_serial: \"127.0.0.1:5555\"", "adb_serial: \"127.0.0.1:5555\"\n  adb_config: '{\"extras\":{\"mumu\":{\"enable\":true}}}'\n  screencap_method: 4\n  input_method: 2", 1)
	valid = strings.Replace(valid, "{action: tap, x: 1750, y: 120}", "{action: tap_text, text: \"Daily\", roi: \"menu\"}", 1)
	if r, e := Parse([]byte(valid)); e != nil || r.Target.ScreencapMethod != 4 || r.Choices[0].Steps[0].Action != "tap_text" {
		t.Fatalf("valid extended recipe rejected: %+v %v", r, e)
	}
}

func TestConditionMatchingAndValidation(t *testing.T) {
	min60, max59 := 60.0, 59.0
	cond := Condition{
		All: []Condition{
			{ROI: "battery", Min: &min60},
			{Any: []Condition{
				{ROI: "results", Contains: "再来一次"},
				{ROI: "results", Contains: "Play Again"},
			}},
		},
	}
	rois := map[string]ROI{
		"battery": {Rect: [4]float64{0, 0, 1, 1}, Type: "ocr_number"},
		"results": {Rect: [4]float64{0, 0, 1, 1}, Type: "ocr_text"},
	}
	if err := cond.Validate(rois); err != nil {
		t.Fatal(err)
	}
	if !cond.Match(map[string]string{"battery": "240/240", "results": "完成  再来一次"}, "") {
		t.Fatal("expected condition to match 240/240 battery and 再来一次")
	}
	if cond.Match(map[string]string{"battery": "40/240", "results": "完成  再来一次"}, "") {
		t.Fatal("matched despite battery < 60")
	}
	lowCond := Condition{ROI: "battery", Max: &max59}
	if !lowCond.Match(map[string]string{"battery": "40/240"}, "") {
		t.Fatal("expected low battery condition to match 40/240")
	}
	if len(cond.ROIs()) != 2 {
		t.Fatalf("expected 2 referenced ROIs, got %v", cond.ROIs())
	}
}
