package bettergi

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseStrategyFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "scripts", "repo", "combat", "测试队-副本.txt"))
	if err != nil {
		t.Fatal(err)
	}
	s := ParseScript(string(raw), false)
	if s.Error != "" {
		t.Fatal(s.Error)
	}
	if !reflect.DeepEqual(s.Authors, []string{"fixture"}) || len(s.Lines) != 3 || !s.Named() {
		t.Fatalf("script: %+v", s)
	}
	names := []string{}
	for _, c := range s.Characters {
		names = append(names, c.Name)
	}
	if !reflect.DeepEqual(names, []string{"钟离", "芙宁娜", "纳西妲"}) {
		t.Fatalf("characters %v", names)
	}
	zl := s.Lines[0].Steps
	want := []MacroStep{
		{Op: "hold", Maa: "LongPressKey", Key: "S", VK: 0x53, MS: 200, Source: "s(0.2)"},
		{Op: "hold", Maa: "LongPressKey", Key: "E", VK: 0x45, MS: 1000, Source: "e(hold)"},
		{Op: "wait", Maa: "DoNothing", MS: 300, Source: "wait(0.3)"},
		{Op: "down", Maa: "KeyDown", Key: "LSHIFT", VK: 0xA0, Source: "keydown(VK_LSHIFT)"},
		{Op: "wait", Maa: "DoNothing", MS: 100, Source: "wait(0.1)"},
		{Op: "up", Maa: "KeyUp", Key: "LSHIFT", VK: 0xA0, Source: "keyup(VK_LSHIFT)"},
	}
	for i := range zl {
		zl[i].Note = ""
	}
	if !reflect.DeepEqual(zl, want) {
		t.Fatalf("钟离 steps:\n%+v\nwant\n%+v", zl, want)
	}
	// Full-width comma separates commands.
	if fu := s.Lines[1].Steps; len(fu) != 2 || fu[0].Key != "E" || fu[1].Key != "Q" {
		t.Fatalf("芙宁娜 steps %+v", fu)
	}
	// round(...) prefixes limit the rest of their part.
	nx := s.Lines[2].Steps
	if len(nx) != 4 || !reflect.DeepEqual(nx[0].Rounds, []int{1}) || !reflect.DeepEqual(nx[2].Rounds, []int{2, 3}) {
		t.Fatalf("纳西妲 steps %+v", nx)
	}
	if nx[1].Op != "press" || nx[1].MS != 500 || nx[2].Op != "click" || nx[2].Repeat != 3 || nx[2].IntervalMS != 200 || nx[3].Key != "SPACE" {
		t.Fatalf("纳西妲 steps %+v", nx)
	}
	if v := ScriptVerdict(s); v.Class != NeedsData {
		t.Fatalf("verdict %+v", v)
	}
}

func TestScriptVerdicts(t *testing.T) {
	cases := []struct {
		text   string
		inline bool
		want   Class
	}{
		{"wait(0.2)", true, Mapped},
		{"j", true, Mapped},
		{"keypress(VK_F),wait(0.5)", true, Mapped},
		{"wait(0,5)", true, Mapped}, // BetterGI reads only the first argument
		{"wait(0.1);芙宁娜 e;玛薇卡 e;", true, NeedsData},
		{"钟离 e(hold)", true, NeedsData},
		{"万叶 e(wait,hold),attack(0.2)", true, EngineGap},
		{"keydown(VK_LCONTROL),wait(2),keyup(VK_LCONTROL),wait(1),keypress(VK_MBUTTON)", true, EngineGap},
		{"雷电将军 e,moveby(100,0)", false, EngineGap},
		{"dash", true, EngineGap},
		{"e", false, Invalid},             // strategy files need a character prefix
		{"钟离 fly(1)", false, Invalid},     // unknown method
		{"钟离 attack(0.2", false, Invalid}, // unbalanced
		{"钟离 round(0),e", false, Invalid},
		{"钟离 e,round(1)", false, NeedsData}, // a late round(...) is a no-op
	}
	for _, c := range cases {
		if v := ScriptVerdict(ParseScript(c.text, c.inline)); v.Class != c.want {
			t.Errorf("%q (inline %v): %s (%s), want %s", c.text, c.inline, v.Class, v.Reason, c.want)
		}
	}
	s := ParseScript("// 作者: someone\n# comment\n\n钟离 e;芙宁娜 q", false)
	if len(s.Lines) != 2 || s.Authors[0] != "someone" {
		t.Fatalf("%+v", s)
	}
	if u := ParseScript("雷电将军 e,moveby(100,0),click(right)", false).Unsupported(); len(u) != 2 || u[0].Source != "moveby(100,0)" {
		t.Fatalf("unsupported %+v", u)
	}
}

func TestVirtualKeys(t *testing.T) {
	for arg, vk := range map[string]int{"VK_E": 0x45, "e": 0x45, "VK_LCONTROL": 0xA2, "space": 0x20, "VK_F5": 0x74, "VK_1": 0x31} {
		if _, got, ok := VirtualKey(arg); !ok || got != vk {
			t.Errorf("VirtualKey(%q) = %#x, %v; want %#x", arg, got, ok, vk)
		}
	}
	if _, _, ok := VirtualKey("VK_NOPE"); ok {
		t.Error("unknown key resolved")
	}
}
