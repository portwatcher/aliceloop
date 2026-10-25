package recipe

import (
	"slices"
	"strings"
	"testing"
)

func TestConditionMatchesDistinguishesCompleteChineseLabels(t *testing.T) {
	c := Condition{ROI: "screen", Matches: `(?:^|\s)合成(?:\s|$)`}
	rois := map[string]ROI{"screen": {Type: "screen_text"}}
	if err := c.Validate(rois); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"合成", true}, {"F 合成", true}, {"F\t合成\nUID: 123", true}, {"菜单 合成 次数", true},
		{"合成台", false}, {"炼金合成", false}, {"F 合成材料", false}, {"", false}, {"  \t\n", false},
	} {
		if got := c.Match(map[string]string{"screen": tc.text}, ""); got != tc.want {
			t.Fatalf("%q: %v want%v", tc.text, got, tc.want)
		}
	}
	if c.Match(nil, "") {
		t.Fatal("missing reading matched")
	}
	if !slices.Equal(c.ROIs(), []string{"screen"}) {
		t.Fatalf("reference lost: %v", c.ROIs())
	}
}

func TestConditionMatchesUsesOriginalFullReadingWithoutNumericExtraction(t *testing.T) {
	for _, tc := range []struct {
		pattern, text string
		want          bool
	}{
		{`^\s+F\s+$`, "  F \t", true},
		{`^F$`, "f", false}, {`(?i)^F$`, "f", true},
		{`^3$`, "3/5", false}, {`^3/5$`, "3/5", true},
		{`领取$`, strings.Repeat("菜单 ", 500) + "领取", true},
		{`.*`, "", false}, {`^$`, "", false}, {`.*`, " \n\t", false},
	} {
		c := Condition{ROI: "screen", Matches: tc.pattern}
		if got := c.Match(map[string]string{"screen": tc.text}, ""); got != tc.want {
			t.Fatalf("pattern%q text%q got%v", tc.pattern, tc.text, got)
		}
	}
}

func TestConditionMatchesValidationAndInvalidRuntimeFailClosed(t *testing.T) {
	rois := map[string]ROI{"screen": {Type: "screen_text"}}
	for _, c := range []Condition{
		{Matches: `next`}, {ROI: "missing", Matches: `next`}, {ROI: "screen", Matches: `[`},
		{ROI: "screen", Matches: `(?=next)`}, {ROI: "screen", Matches: strings.Repeat("界", 257)},
		{ROI: "screen", Matches: `.*`, Empty: true},
	} {
		if err := c.Validate(rois); err == nil {
			t.Fatalf("invalid matches accepted: %+v", c)
		}
	}
	for _, pattern := range []string{`[`, `(?=next)`, strings.Repeat("界", 257)} {
		if (Condition{ROI: "screen", Matches: pattern}).Match(map[string]string{"screen": "next"}, "") {
			t.Fatalf("invalid expression matched: %q", pattern)
		}
	}
	if err := (Condition{ROI: "screen", Matches: strings.Repeat("界", 256)}).Validate(rois); err != nil {
		t.Fatal("Unicode bound counted bytes:", err)
	}
}

func TestConditionMatchesComposesWithBooleanRepeatAndWorldCompletion(t *testing.T) {
	rois := map[string]ROI{"screen": {Type: "screen_text"}, "count": {Type: "ocr_number"}}
	one := 1.0
	c := Condition{All: []Condition{{ROI: "screen", Matches: `(?:^|\s)合成(?:\s|$)`}, {ROI: "count", Min: &one}}}
	for _, text := range []string{"合成", "合成台"} {
		want := text == "合成"
		if got := c.Match(map[string]string{"screen": text, "count": "2"}, ""); got != want {
			t.Fatal("all did not preserve regex predicate")
		}
	}
	p := StageRepeat{While: Condition{Any: []Condition{{ROI: "screen", Matches: `^继续$`}, {ROI: "count", Min: &one}}}}
	if got, err := p.Evaluate(map[string]string{"screen": "离开", "count": "0"}, rois); err != nil || got {
		t.Fatalf("valid observed false: %v %v", got, err)
	}
	if _, err := p.Evaluate(map[string]string{"screen": "", "count": "1"}, rois); err == nil {
		t.Fatal("repeat hid missing regex observation")
	}
	r := occlusionRecipe()
	r.Stages[0].Until = &Condition{ROI: "prompt", Matches: `(?:^|\s)Interact(?:\s|$)`}
	if err := r.validateMapTargetOcclusion(); err != nil {
		t.Fatal("regex world observation rejected:", err)
	}
}
