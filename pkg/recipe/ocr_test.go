package recipe

import (
	"encoding/json"
	"strings"
	"testing"
)

func withColorFilter(filter string) Recipe {
	b := MenuChain()
	b.Nodes = append(b.Nodes,
		Node{Name: "White", Recognition: Recognition{Type: ColorMatch, ROI: &[4]int{0, 0, 100, 40},
			Color: &ColorParams{Method: 4, Lower: [][]int{{165, 165, 165}}, Upper: [][]int{{255, 255, 255}}, Count: 1}}, Action: Action{Type: DoNothing}},
		Node{Name: "Objective", Recognition: Recognition{Type: OCR, ROI: &[4]int{0, 0, 100, 40},
			OCR: &OCRParams{Expected: []string{"(?i)defeat"}, ColorFilter: filter}}, Action: Action{Type: DoNothing}})
	return b
}

// An OCR's color_filter names a ColorMatch node and reaches Maa's OCR
// as it is: Maa binarizes the crop by that node's colours first.
func TestOCRColorFilterReachesThePipeline(t *testing.T) {
	b := withColorFilter("White")
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := b.MaaPipeline()
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]struct {
		Recognition struct {
			Param map[string]any `json:"param"`
		} `json:"recognition"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if got := p["Objective"].Recognition.Param["color_filter"]; got != "White" {
		t.Fatalf("color_filter = %v, want White", got)
	}
	if _, ok := p["White"].Recognition.Param["color_filter"]; ok {
		t.Fatal("a node without a filter got one")
	}
}

func TestOCRColorFilterMustNameANode(t *testing.T) {
	err := withColorFilter("Grey").Validate()
	if err == nil || !strings.Contains(err.Error(), `color_filter refers to undefined node "Grey"`) {
		t.Fatalf("err = %v", err)
	}
}
