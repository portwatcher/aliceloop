package loop

import (
	"context"
	"image"
	"testing"

	"github.com/portwatcher/aliceloop/pkg/bridge"
	"github.com/portwatcher/aliceloop/pkg/recipe"
)

func TestOCRTextGroupRequiresUniqueWholePattern(t *testing.T) {
	const pattern = `^\s*([0-9]+)\s*/\s*([0-9]+)\s*$`
	for _, tc := range []struct {
		text, pattern string
		group         int
		want          string
	}{
		{"124 / 1", pattern, 1, "124"}, {"124 / 1", pattern, 2, "1"},
		{"0 / 60", pattern, 1, "0"}, {" 124 / 1 ", pattern, 0, " 124 / 1 "},
		{"124", pattern, 1, ""}, {"124/", pattern, 1, ""}, {"/1", pattern, 2, ""},
		{"124/1 20/3", `([0-9]+)/([0-9]+)`, 1, ""},
		{"123", `^([0-9]+)(/([0-9]+))?$`, 3, ""},
		{"123 ", `^([0-9]+)(\s+)$`, 2, ""},
		{"123 ", `^([0-9]+\s+)$`, 1, "123"},
	} {
		got, err := extractOCRText(tc.text, tc.pattern, tc.group)
		if err != nil || got != tc.want {
			t.Errorf("text=%q group=%d got=%q want=%q error=%v", tc.text, tc.group, got, tc.want, err)
		}
	}
	for _, group := range []int{-1, 3} {
		if _, err := extractOCRText("124/1", pattern, group); err == nil {
			t.Errorf("invalid group %d accepted", group)
		}
	}
}

type groupOCRDriver struct {
	bridge.TargetDriver
	text string
}

func (d groupOCRDriver) RecognizeROI(context.Context, image.Image, [4]float64, string) (string, []bridge.TextBlock, error) {
	return d.text, []bridge.TextBlock{{Text: d.text, Confidence: 1, X: 1, Y: 1, W: 50, H: 20}}, nil
}

func TestOCRTextGroupProducesStrictSnapshotOperands(t *testing.T) {
	e := Engine{Driver: groupOCRDriver{text: "124 / 1"}}
	roi := recipe.ROI{Type: "ocr_number", Rect: [4]float64{0, 0, 1, 1}, TextPattern: `^\s*([0-9]+)\s*/\s*([0-9]+)\s*$`}
	readings := map[string]string{}
	for i, name := range []string{"stock", "cost"} {
		roi.TextGroup = i + 1
		text, blocks, err := e.recognizeROI(context.Background(), image.NewRGBA(image.Rect(0, 0, 100, 50)), name, roi, nil)
		if err != nil || len(blocks) != 1 {
			t.Fatalf("recognize %s: %q %v", name, text, err)
		}
		readings[name] = text
	}
	baseline, err := recipe.CaptureNumbers([]string{"stock", "cost"}, readings, 0)
	if err != nil {
		t.Fatal(err)
	}
	compare := recipe.Condition{Compare: &recipe.NumericCompare{LeftROI: "stock", RightROI: "cost", Op: "gte"}}
	if !compare.Match(readings, "") {
		t.Fatal("extracted whole numbers did not support a strict current comparison")
	}
	check := recipe.NumericDelta{ROI: "stock", Equals: recipe.NumericChange{AmountROI: "cost", Sign: -1}}
	if _, err := check.Verify(map[string]string{"stock": "123"}, baseline); err != nil {
		t.Fatal(err)
	}
	e.Driver = groupOCRDriver{text: "124"}
	text, blocks, err := e.recognizeROI(context.Background(), image.NewRGBA(image.Rect(0, 0, 100, 50)), "cost", roi, nil)
	if err != nil || text != "" || blocks != nil {
		t.Fatalf("clipped ratio supplied evidence: %q %v %v", text, blocks, err)
	}
	readings["cost"] = text
	for _, op := range []string{"gte", "ne"} {
		compare.Compare.Op = op
		if compare.Match(readings, "") {
			t.Errorf("clipped ratio authorized %s comparison", op)
		}
	}
}
